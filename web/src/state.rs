//! What every page shares: who is logged in, what the bot is doing, and the
//! connection that keeps it up to date.

use std::{any::Any, collections::HashMap};

use gloo_timers::future::TimeoutFuture;
use leptos::{prelude::*, task::spawn_local};
use serde::de::DeserializeOwned;
use serde_json::Value;
use web_sys::{AbortController, VisibilityState};

use crate::api::*;

#[derive(Clone, Copy, PartialEq, Debug)]
pub enum Page {
    Home,
    Music,
    Members,
    Moderation,
    Ranking,
    Welcome,
    Presence,
    Settings,
}

impl Page {
    pub const ALL: [Page; 8] = [
        Page::Home,
        Page::Music,
        Page::Members,
        Page::Moderation,
        Page::Ranking,
        Page::Welcome,
        Page::Presence,
        Page::Settings,
    ];

    /// Its title, icon, and the feature it needs.
    pub fn about(self) -> (&'static str, &'static str, &'static str) {
        match self {
            Page::Home => ("Home", "home", ""),
            Page::Music => ("Music", "music", "music"),
            Page::Members => ("Members", "members", ""),
            Page::Moderation => ("Moderation", "shield", ""),
            Page::Ranking => ("Ranking", "trophy", "ranking"),
            Page::Welcome => ("Welcome", "welcome", ""),
            Page::Presence => ("Presence", "badge", ""),
            Page::Settings => ("Settings", "gear", ""),
        }
    }

    pub fn link(self) -> String {
        format!("#{}", self.about().0.to_lowercase())
    }

    fn from_link(link: &str) -> Page {
        let link = link.to_lowercase();
        Page::ALL.into_iter().find(|p| p.link() == link).unwrap_or(Page::Home)
    }
}

/// A question before something important.
#[derive(Clone)]
pub struct Question {
    pub title: String,
    pub text: String,
    pub yes: &'static str,
    pub run: Callback<()>,
}

#[derive(Clone, PartialEq)]
pub struct Toast {
    pub id: u32,
    pub text: String,
    pub bad: bool,
}

/// The last answers for the pages, so they're there at once on the next visit.
/// Only in memory, and only for this login and this server.
#[derive(Default)]
struct Known {
    /// Goes up when everything is forgotten, so late answers aren't kept.
    age: u32,
    answers: HashMap<String, Box<dyn Any + Send + Sync>>,
}

/// What a page asked for: nothing yet, the answer, or why there's none.
pub type Answer<T> = Option<Result<T, Failed>>;

#[derive(Clone, Copy)]
pub struct App {
    pub hello: RwSignal<Option<Hello>>,
    /// Why the login page is shown, if there's something to say.
    pub login_note: RwSignal<String>,
    pub page: RwSignal<Page>,
    pub offline: RwSignal<bool>,
    pub closed: RwSignal<bool>,

    pub status: RwSignal<Option<Status>>,
    pub music: RwSignal<Option<Player>>,
    pub music_at: RwSignal<f64>,
    pub presence: RwSignal<Option<Presence>>,
    pub presence_at: RwSignal<f64>,
    pub log: RwSignal<Vec<String>>,
    log_next: RwSignal<i64>,
    pub show_log: RwSignal<bool>,
    seen: RwSignal<Seen>,

    pub servers: RwSignal<Option<Vec<Named>>>,
    pub guild: RwSignal<String>,
    pub setup: RwSignal<Option<Setup>>,
    /// Settings were saved that the running bot doesn't use yet.
    pub restart: RwSignal<bool>,
    /// The first start is going on, so the guide stays until its last step.
    pub guiding: RwSignal<bool>,
    /// The member to open on the Members page.
    pub member: RwSignal<String>,

    /// The time, every second.
    pub now: RwSignal<f64>,
    pub toasts: RwSignal<Vec<Toast>>,
    pub question: RwSignal<Option<Question>>,
    waiting: StoredValue<Option<AbortController>, LocalStorage>,
    known: StoredValue<Known>,
}

pub fn app() -> App {
    expect_context()
}

fn address_hash() -> String {
    window().location().hash().unwrap_or_default()
}

impl App {
    fn new(now: f64) -> App {
        App {
            hello: RwSignal::new(None),
            login_note: RwSignal::new(String::new()),
            page: RwSignal::new(Page::Home),
            offline: RwSignal::new(false),
            closed: RwSignal::new(false),
            status: RwSignal::new(None),
            music: RwSignal::new(None),
            music_at: RwSignal::new(0.0),
            presence: RwSignal::new(None),
            presence_at: RwSignal::new(0.0),
            log: RwSignal::new(vec![]),
            log_next: RwSignal::new(0),
            show_log: RwSignal::new(false),
            seen: RwSignal::new(Seen::default()),
            servers: RwSignal::new(None),
            guild: RwSignal::new(String::new()),
            setup: RwSignal::new(None),
            restart: RwSignal::new(false),
            guiding: RwSignal::new(false),
            member: RwSignal::new(String::new()),
            now: RwSignal::new(now),
            toasts: RwSignal::new(vec![]),
            question: RwSignal::new(None),
            waiting: StoredValue::new_local(None),
            known: StoredValue::new(Known::default()),
        }
    }

    pub fn start() -> App {
        let app = App::new(js_sys::Date::now());
        provide_context(app);
        set_interval(
            move || app.now.set(js_sys::Date::now()),
            std::time::Duration::from_secs(1),
        );
        // the bot may have been invited somewhere
        set_interval(
            move || {
                if app.online()
                    && app.me_untracked().is_some()
                    && document().visibility_state() != VisibilityState::Hidden
                {
                    app.load_servers();
                }
            },
            std::time::Duration::from_secs(30),
        );
        window_event_listener(leptos::ev::hashchange, move |_| {
            let hash = address_hash();
            if hash.starts_with("#login=") {
                spawn_local(app.enter());
            } else {
                app.page.set(Page::from_link(&hash));
            }
        });
        // ask at once for what a page or server needs
        Effect::new(move |_| {
            app.guild.track();
            app.page.track();
            app.show_log.track();
            app.ask_again();
        });
        let state = Memo::new(move |_| (app.me().is_some(), app.state()));
        Effect::new(move |_| {
            let (known, state) = state.get();
            if known && state == "online" {
                app.restart.set(false);
                app.load_servers();
            }
            // untracked, or a new name would count as a restart
            if app.me_untracked().is_some_and(|m| m.owner) {
                app.load_setup();
            }
        });
        spawn_local(app.enter());
        spawn_local(app.keep_up());
        app
    }

    pub fn me(self) -> Option<Me> {
        self.hello.read().as_ref().and_then(|h| h.me.clone())
    }
    pub fn owner(self) -> bool {
        self.me().is_some_and(|m| m.owner)
    }
    /// Sitting at the computer the bot runs on.
    pub fn local(self) -> bool {
        self.me().is_some_and(|m| m.local)
    }
    pub fn state(self) -> String {
        self.status.read().as_ref().map(|s| s.state.clone()).unwrap_or_default()
    }
    pub fn online(self) -> bool {
        self.state() == "online"
    }
    /// Is this part of the bot switched on?
    pub fn on(self, feature: &str) -> bool {
        feature.is_empty()
            || self
                .status
                .read()
                .as_ref()
                .is_none_or(|s| s.features.get(feature).copied().unwrap_or(true))
    }
    pub fn may_see(self, page: Page) -> bool {
        let on = page != Page::Welcome || self.on("welcome") || self.on("roles");
        on && self.on(page.about().2) && (self.owner() || matches!(page, Page::Home | Page::Music))
    }
    pub fn guild_name(self) -> String {
        let guild = self.guild.get();
        self.servers
            .read()
            .iter()
            .flatten()
            .find(|g| g.id == guild)
            .map(|g| g.name.clone())
            .unwrap_or("this server".into())
    }
    /// Where the song is now, in seconds.
    pub fn position(self) -> i64 {
        let music = self.music.read();
        let Some(m) = music.as_ref() else { return 0 };
        let passed = if m.paused {
            0.0
        } else {
            (self.now.get() - self.music_at.get()).max(0.0) / 1000.0
        };
        let at = m.position + passed as i64;
        match m.current.as_ref().and_then(|t| t.duration) {
            Some(end) => at.min(end),
            None => at,
        }
    }

    pub fn toast(self, text: impl Into<String>, bad: bool) {
        let text = text.into();
        let id = self.toasts.read_untracked().last().map_or(1, |t| t.id + 1);
        self.toasts.update(|all| {
            all.retain(|t| t.text != text);
            all.push(Toast { id, text, bad });
            if all.len() > 3 {
                all.remove(0);
            }
        });
        spawn_local(async move {
            TimeoutFuture::new(if bad { 12_000 } else { 5_000 }).await;
            self.toasts.update(|all| all.retain(|t| t.id != id));
        });
    }

    /// Shows what went wrong; an ended login brings back the login page.
    pub fn failed(self, e: Failed) {
        if e.code == 401 {
            self.logged_out("Your login has ended.");
        } else {
            if e.code == 0 {
                self.ask_again(); // to find out whether the connection is gone
            }
            self.toast(e.text, true);
        }
    }

    fn forget(self) {
        self.known.update_value(|k| {
            k.age += 1;
            k.answers.clear();
        });
        self.member.set(String::new());
    }

    /// Keeps an answer, unless everything was forgotten since it was asked for.
    fn keep<T: Send + Sync + 'static>(self, age: u32, key: String, answer: T) -> bool {
        let mut kept = false;
        self.known.update_value(|k| {
            kept = k.age == age;
            if kept {
                k.answers.insert(key, Box::new(answer));
            }
        });
        kept
    }

    fn recall<T: Clone + 'static>(self, key: &str) -> Option<T> {
        self.known
            .with_value(|k| k.answers.get(key).and_then(|a| a.downcast_ref::<T>()).cloned())
    }

    /// Changes the server that the pages are about.
    pub fn open_server(self, id: String) {
        if self.guild.get_untracked() != id {
            self.forget();
            self.guild.set(id);
        }
    }

    /// A request about the selected server, if there is one.
    pub fn here(self) -> Option<Request> {
        let guild = self.guild.get();
        (!guild.is_empty()).then(|| Request {
            guild,
            ..Default::default()
        })
    }

    /// What the server answers to `request`: the last known answer at once, then the
    /// newest one. The callback asks again.
    pub fn remember<T>(
        self,
        op: &'static str,
        request: impl Fn() -> Option<Request> + 'static,
    ) -> (RwSignal<Answer<T>>, Callback<Reply>)
    where
        T: Clone + PartialEq + DeserializeOwned + Send + Sync + 'static,
    {
        let data = RwSignal::new(None);
        let again = RwSignal::new(());
        let newest = StoredValue::new(0);
        let show = move |answer: Answer<T>| {
            // lists keep their place if nothing is new
            if data.try_with_untracked(|d| *d != answer) == Some(true) {
                data.set(answer);
            }
        };
        Effect::new(move |before: Option<String>| {
            again.track();
            newest.update_value(|n| *n += 1);
            let turn = newest.get_value();
            let Some(request) = request() else {
                show(None);
                return String::new();
            };
            let guild = request.guild.clone();
            let body = Value::from(request);
            let key = format!("{op} {body}");
            match self.recall(&key) {
                Some(known) => show(Some(Ok(known))),
                None if before.as_ref() != Some(&guild) => show(None),
                None => {}
            }
            let age = self.known.with_value(|k| k.age);
            spawn_local(async move {
                let answer = call::<T>(op, &body).await;
                // a page that was left still keeps its answer for the next visit
                let old = newest.try_get_value().is_some_and(|n| n != turn);
                if old || self.known.with_value(|k| k.age) != age {
                    return;
                }
                match answer {
                    Ok(answer) => {
                        self.keep(age, key, answer.clone());
                        show(Some(Ok(answer)));
                    }
                    Err(e) if e.code == 401 => self.failed(e),
                    // no connection, or too many requests: what's there may still be right
                    Err(e) if matches!(e.code, 0 | 429) && self.recall::<T>(&key).is_some() => {
                        if newest.try_get_value().is_some() {
                            self.failed(e);
                        }
                    }
                    Err(e) => {
                        self.known.update_value(|k| {
                            k.answers.remove(&key);
                        });
                        show(Some(Err(e)));
                    }
                }
            });
            guild
        });
        (data, Callback::new(move |_| again.set(())))
    }

    pub fn logged_out(self, note: &str) {
        self.forget();
        self.login_note.set(note.into());
        self.hello.update(|h| {
            if let Some(h) = h {
                h.me = None;
            }
        });
        self.servers.set(None);
        self.music.set(None);
        self.presence.set(None);
        self.setup.set(None);
        self.log.set(vec![]);
        self.log_next.set(0);
        self.seen.set(Seen::default());
    }

    pub fn load_servers(self) {
        spawn_local(async move {
            let Ok(list) = call::<Vec<Named>>(op::SERVERS, &Value::Null).await else {
                return; // asked again when the bot is online
            };
            let has = |id: &str| list.iter().any(|g| g.id == id);
            if !has(&self.guild.get_untracked()) {
                let first = self.me_untracked().map(|m| m.guild).filter(|g| has(g));
                self.open_server(first.or(list.first().map(|g| g.id.clone())).unwrap_or_default());
            }
            if self.servers.read_untracked().as_ref() != Some(&list) {
                self.servers.set(Some(list));
            }
        });
    }

    fn me_untracked(self) -> Option<Me> {
        self.hello.read_untracked().as_ref().and_then(|h| h.me.clone())
    }

    pub fn load_setup(self) {
        spawn_local(async move {
            if let Ok(setup) = call::<Setup>(op::SETUP, &Value::Null).await {
                if !setup.token_set || setup.owner_id.is_empty() {
                    self.guiding.set(true);
                }
                self.setup.set(Some(setup));
            }
        });
    }

    /// Logs in with the code in the address, if there's one, and finds out who we are.
    async fn enter(self) {
        let hash = address_hash();
        if let Some(code) = hash.strip_prefix("#login=") {
            // it must not stay in the address or the history
            if let Ok(history) = window().history() {
                let _ = history.replace_state_with_url(&wasm_bindgen::JsValue::NULL, "", Some("/"));
            }
            let request = Request {
                code: code.into(),
                ..Default::default()
            };
            match call::<Reply>(op::LOGIN, &request.into()).await {
                Ok(_) => self.forget(), // it may be someone else now
                Err(e) => self.login_note.set(e.text),
            }
        } else if hash == "#error" {
            self.login_note
                .set("Logging in with Discord didn't work. Try it again.".into());
        } else {
            self.page.set(Page::from_link(&hash));
        }
        loop {
            match call::<Hello>(op::HELLO, &Value::Null).await {
                Ok(hello) => {
                    document().set_title(&hello.name);
                    let known = hello.me.is_some();
                    self.offline.set(false);
                    self.hello.set(Some(hello));
                    if known {
                        self.login_note.set(String::new());
                    }
                    self.ask_again();
                    return;
                }
                Err(_) => {
                    self.offline.set(true);
                    TimeoutFuture::new(3_000).await;
                }
            }
        }
    }

    /// Ends the waiting call, so a new one asks for what's needed now.
    pub fn ask_again(self) {
        self.waiting.with_value(|w| {
            if let Some(w) = w {
                w.abort();
            }
        });
    }

    /// Something was shown before the bot confirmed it, but it didn't work.
    pub fn undo(self) {
        self.seen.update(|s| s.music.clear());
        self.ask_again();
    }

    /// Asks the player for something and shows it at once. If it doesn't work, the
    /// player goes back to how it was, with a message.
    pub async fn player_now(self, request: Request, change: impl FnOnce(&mut Player)) {
        let before = (self.music.get_untracked(), self.music_at.get_untracked());
        let at = untrack(|| self.position());
        self.music.update(|m| {
            if let Some(m) = m {
                m.position = at;
                change(m);
            }
        });
        let now = js_sys::Date::now();
        self.now.set(now);
        self.music_at.set(now);
        let guess = self.music.get_untracked();
        match call::<Reply>(op::PLAYER, &request.into()).await {
            Ok(reply) if reply.text.is_empty() => {}
            Ok(reply) => self.toast(reply.text, false),
            Err(e) => {
                // unless something newer is shown already
                if self.music.read_untracked() == guess {
                    self.music.set(before.0);
                    self.music_at.set(before.1);
                }
                self.failed(e);
                self.undo();
            }
        }
    }

    /// Keeps asking the server what's new. It answers when there is something.
    async fn keep_up(self) {
        let mut failures = 0;
        let mut guild = String::new();
        loop {
            let hidden =
                document().visibility_state() == VisibilityState::Hidden && self.status.read_untracked().is_some();
            if hidden || self.me_untracked().is_none() || self.closed.get_untracked() {
                TimeoutFuture::new(50).await;
                continue;
            }
            if guild != self.guild.get_untracked() {
                guild = self.guild.get_untracked();
                self.music.set(None);
                self.seen.update(|s| s.music.clear());
            }
            let page = self.page.get_untracked();
            let log = self.show_log.get_untracked();
            let watch = Watch {
                guild: guild.clone(),
                music: !guild.is_empty() && matches!(page, Page::Home | Page::Music),
                presence: page == Page::Presence,
                log: log.then(|| self.log_next.get_untracked()),
                seen: self.seen.get_untracked(),
            };
            let stop = AbortController::new().ok();
            self.waiting.set_value(stop.clone());
            let signal = stop.as_ref().map(|s| s.signal());
            let body = serde_json::to_value(&watch).unwrap_or_default();
            let answer = call_until::<Live>(op::LIVE, &body, signal.as_ref()).await;
            match answer {
                Ok(live) => {
                    failures = 0;
                    self.offline.set(false);
                    if guild == self.guild.get_untracked() {
                        self.take(live);
                    }
                }
                Err(_) if signal.is_some_and(|s| s.aborted()) => {}
                Err(e) if e.code == 401 => self.logged_out("Your login has ended."),
                Err(_) => {
                    failures += 1;
                    self.offline.set(failures > 1);
                    self.seen.set(Seen::default()); // so the next answer comes at once
                    TimeoutFuture::new(1000 * failures.min(5)).await;
                }
            }
        }
    }

    fn take(self, live: Live) {
        let now = js_sys::Date::now();
        self.now.set(now);
        if live.status.is_some() {
            self.status.set(live.status);
        }
        if live.music.is_some() {
            self.music_at.set(now);
            self.music.set(live.music);
        }
        if live.presence.is_some() {
            self.presence_at.set(now);
            self.presence.set(live.presence);
        }
        if let Some(lines) = live.log {
            self.log.update(|all| {
                if live.log_next < self.log_next.get_untracked() {
                    all.clear(); // the program was started again
                }
                all.extend(lines);
                let extra = all.len().saturating_sub(1000);
                all.drain(..extra);
            });
            self.log_next.set(live.log_next);
        }
        self.seen.set(live.seen);
    }
}

#[cfg(test)]
mod tests {
    use super::*;

    fn with_answer() -> App {
        let app = App::new(0.0);
        app.open_server("1".into());
        assert!(app.keep(app.known.with_value(|k| k.age), "members".into(), 7));
        app.member.set("5".into());
        assert_eq!(app.recall::<i32>("members"), Some(7));
        app
    }

    fn forgotten(app: App) {
        assert_eq!(app.recall::<i32>("members"), None);
        assert_eq!(app.member.get_untracked(), "");
        // an answer that was still on its way
        assert!(!app.keep(1, "members".into(), 8));
        assert_eq!(app.recall::<i32>("members"), None);
    }

    #[test]
    fn answers_are_forgotten_on_logout() {
        Owner::new().with(|| {
            let app = with_answer();
            app.logged_out("");
            forgotten(app);
        });
    }

    #[test]
    fn answers_are_forgotten_when_the_login_ends() {
        Owner::new().with(|| {
            let app = with_answer();
            app.failed(Failed {
                code: 401,
                text: String::new(),
            });
            forgotten(app);
        });
    }

    #[test]
    fn answers_are_forgotten_on_another_server() {
        Owner::new().with(|| {
            let app = with_answer();
            app.open_server("1".into());
            assert_eq!(app.recall::<i32>("members"), Some(7));
            app.open_server("2".into());
            forgotten(app);
        });
    }
}
