//! What every page shares: who is logged in, what the bot is doing, and the
//! connection that keeps it up to date.

use gloo_timers::future::TimeoutFuture;
use leptos::{prelude::*, task::spawn_local};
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
}

pub fn app() -> App {
    expect_context()
}

fn address_hash() -> String {
    window().location().hash().unwrap_or_default()
}

impl App {
    pub fn start() -> App {
        let app = App {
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
            now: RwSignal::new(js_sys::Date::now()),
            toasts: RwSignal::new(vec![]),
            question: RwSignal::new(None),
            waiting: StoredValue::new_local(None),
        };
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

    pub fn logged_out(self, note: &str) {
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
                self.guild
                    .set(first.or(list.first().map(|g| g.id.clone())).unwrap_or_default());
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
            if let Err(e) = call::<Reply>(op::LOGIN, &request.into()).await {
                self.login_note.set(e.text);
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
