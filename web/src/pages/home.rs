use leptos::prelude::*;
use serde_json::Value;
use web_sys::VisibilityState;

use super::{
    guide::{LogBox, invite_link},
    music::Playing,
};
use crate::{api::op, state::*, ui::*};

/// What each state of the bot means: its title, an explanation, and a colour.
fn explain(state: &str) -> (&'static str, &'static str, &'static str) {
    match state {
        "online" => ("The bot is online", "It's working in your servers.", "good"),
        "stopped" => ("The bot is off", "Nobody can use it until it's started.", ""),
        "installing" => ("Installing", "This can take a few minutes.", "wait"),
        "building" => ("Getting ready", "The first time takes a few minutes.", "wait"),
        "starting" => ("Starting", "It's logging in to Discord.", "wait"),
        "restarting" => ("Restarting", "It stopped by itself and is trying again.", "wait"),
        _ => ("One moment", "Looking what the bot is doing.", "wait"),
    }
}

#[component]
pub fn Home() -> impl IntoView {
    let app = app();
    let about = move || explain(&app.state());
    let log = RwSignal::new(false);
    app.show_log.set(false);
    view! {
        <h1>{move || format!("Hello{}", app.me().filter(|m| !m.local).map(|m| format!(", {}", m.name)).unwrap_or_default())}</h1>
        <section class="card state" role="status">
            <span class=move || format!("dot {}", about().2) aria-hidden="true"></span>
            <div><h2>{move || about().0}</h2><p class="muted">{move || about().1}</p></div>
            <Show when=move || app.owner()>
                {move || match app.state().as_str() {
                    "stopped" => view! { <Act op=op::START class="main" request=|_| Ok(Value::Null)><Icon name="power"/>"Start"</Act> }.into_any(),
                    "installing" | "" => ().into_any(),
                    _ => view! {
                        <Act op=op::STOP request=|_| Ok(Value::Null) ask=move |_| ("Stop the bot?".into(), "It goes offline in every server, and the music stops. You can start it again here.".into(), "Stop the bot")>"Stop"</Act>
                    }.into_any(),
                }}
            </Show>
        </section>
        <Attention/>
        <Show when=move || app.on("music") && app.online()>
            <Card title="Now playing">
                <Playing/>
                <a class="button" href="#music">"Open the music page"</a>
            </Card>
        </Show>
        <Show when=move || app.on("music") && app.online() && app.servers.read().as_ref().is_some_and(|s| s.len() > 1)>
            <Everywhere/>
        </Show>
        <Show when=move || app.online() && !app.owner() && app.servers.read().as_ref().is_some_and(|s| s.is_empty())>
            <Empty icon="members" title="No server in common" text="You're not in a server with this bot anymore."/>
        </Show>
        <Show when=move || app.owner()>
            <details class="card" on:toggle=move |_| { log.update(|l| *l = !*l); app.show_log.set(log.get_untracked()); }>
                <summary>"What the bot is doing (log)"</summary>
                <Show when=move || log.get()><LogBox/></Show>
            </details>
        </Show>
    }
}

/// What each server is playing. Choosing one opens its music.
#[component]
fn Everywhere() -> impl IntoView {
    let app = app();
    app.load_servers();
    let timer = set_interval_with_handle(
        move || {
            if document().visibility_state() != VisibilityState::Hidden {
                app.load_servers();
            }
        },
        std::time::Duration::from_secs(5),
    );
    on_cleanup(move || {
        if let Ok(timer) = timer {
            timer.clear();
        }
    });
    view! {
        <Card title="Playing in all servers">
            <ul class="songs tall">{move || app.servers.get().unwrap_or_default().into_iter().map(|s| view! {
                <li><a class="pick" href="#music" on:click=move |_| app.open_server(s.id.clone())>
                    <Picture src=s.icon/>
                    <span class="song"><b>{s.name}</b><span class="muted">{if s.note.is_empty() { "Nothing is playing".into() } else { s.note }}</span></span>
                </a></li>
            }).collect_view()}</ul>
        </Card>
    }
}

/// What the owner should look at.
#[component]
fn Attention() -> impl IntoView {
    let app = app();
    let list = move || {
        let mut out: Vec<(String, AnyView)> = vec![];
        if !app.owner() {
            return out;
        }
        let status = app.status.get().unwrap_or_default();
        if !status.note.is_empty() {
            out.push((
                status.note,
                view! { <span class="muted">"Open the log below."</span> }.into_any(),
            ));
        }
        let Some(s) = app.setup.get() else { return out };
        let to_settings = || view! { <a class="button" href="#settings">"Open the settings"</a> }.into_any();
        if !s.error.is_empty() {
            out.push((s.error, ().into_any()));
        }
        for t in s.tools.iter().filter(|t| !t.ok && !t.optional) {
            out.push((format!("Not installed: {} ({}).", t.name, t.what), to_settings()));
        }
        if app.online() && app.servers.read().as_ref().is_some_and(|s| s.is_empty()) {
            out.push(("The bot isn't in any server yet.".into(), view! { <a class="button main" href=invite_link(&s.app_id) target="_blank" rel="noopener noreferrer">"Invite the bot"</a> }.into_any()));
        }
        if app.online() && s.tunnel && status.address.is_empty() && app.on("dashboard") {
            let missing = s.tools.iter().any(|t| t.name == "cloudflared" && !t.ok);
            let why = if missing {
                "cloudflared isn't installed"
            } else {
                "its address isn't ready yet"
            };
            out.push((
                format!("The dashboard only opens on the bot's own computer for now: {why}."),
                to_settings(),
            ));
        }
        out
    };
    move || {
        let list = list();
        (!list.is_empty()).then(|| view! {
            <Card title="Needs your attention">
                <ul class="list">{list.into_iter().map(|(text, more)| view! { <li><Icon name="alert"/><span class="grow">{text}</span>{more}</li> }).collect_view()}</ul>
            </Card>
        })
    }
}
