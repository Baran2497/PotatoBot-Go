//! The first start: one step at a time, until the bot is in a server.

use leptos::prelude::*;
use serde_json::Value;

use crate::{api::*, state::*, ui::*};

const PORTAL: &str = "https://discord.com/developers/applications";

pub fn invite_link(app_id: &str) -> String {
    format!(
        "https://discord.com/oauth2/authorize?client_id={app_id}&scope=bot+applications.commands&permissions=1375198112790"
    )
}

#[component]
pub fn Guide() -> impl IntoView {
    let app = app();
    // the first step that isn't done yet
    let step = Memo::new(move |_| {
        let setup = app.setup.read();
        let Some(s) = setup.as_ref() else { return 0 };
        let servers = app.servers.read().as_ref().is_some_and(|s| !s.is_empty());
        if s.tools.iter().any(|t| !t.ok && !t.optional) {
            1
        } else if !s.token_set {
            2
        } else if s.owner_id.is_empty() {
            3
        } else if !app.online() {
            4
        } else if !servers {
            5
        } else {
            6
        }
    });
    // a new server is noticed without a click
    let timer = set_interval_with_handle(
        move || {
            if app.online() && step.get_untracked() == 5 {
                app.load_servers()
            }
        },
        std::time::Duration::from_secs(4),
    );
    on_cleanup(move || {
        if let Ok(timer) = timer {
            timer.clear();
        }
    });
    let row = move |n: i32, title: &'static str, body: fn() -> AnyView| {
        view! {
            <li class:done=move || { step.get() > n } class:now=move || step.get() == n aria-current=move || (step.get() == n).then_some("step")>
                <span class="mark" aria-hidden="true">{move || if step.get() > n { "✓".to_string() } else { n.to_string() }}</span>
                <div>
                    <h2>{title}<span class="hidden">{move || if step.get() > n { " (done)" } else { "" }}</span></h2>
                    {move || (step.get() == n).then(body)}
                </div>
            </li>
        }
    };
    view! {
        <h1>"Let's set up your bot"</h1>
        <p class="muted">"Five steps, about ten minutes. Everything stays on this computer."</p>
        <Show when=move || step.get() != 0 fallback=Loading>
            <Show when=move || { app.local() || step.get() > 3 } fallback=|| view! { <Empty icon="alert" title="Finish the setup at the bot's computer" text="The token and the owner can only be filled in there."/> }>
                <ol class="steps">
                    {row(1, "Install what the bot needs", || view! { <Install/> }.into_any())}
                    {row(2, "Create your bot and add its token", || view! { <Token/> }.into_any())}
                    {row(3, "Tell the bot who you are", || view! { <OwnerId/> }.into_any())}
                    {row(4, "Start the bot", || view! { <Start/> }.into_any())}
                    {row(5, "Invite it to your server", || view! { <Invite/> }.into_any())}
                </ol>
                <Show when=move || (4..6).contains(&step.get())>
                    <button type="button" class="quiet" on:click=move |_| app.guiding.set(false)>"Do the rest later"</button>
                </Show>
                <Show when=move || step.get() == 6>
                    <Card class="center">
                        <h2>"Your bot is ready 🎉"</h2>
                        <p>"Join a voice channel in Discord and type " <code>"/play"</code> ", or look around here first."</p>
                        <button type="button" class="main" on:click=move |_| app.guiding.set(false)>"Open the dashboard"</button>
                    </Card>
                </Show>
            </Show>
        </Show>
    }
}

/// The tools, and the button to install or update them.
#[component]
pub fn Install() -> impl IntoView {
    let app = app();
    let busy = move || app.state() == "installing";
    let missing = move || {
        app.setup
            .read()
            .as_ref()
            .is_some_and(|s| s.tools.iter().any(|t| !t.ok && !t.optional))
    };
    view! {
        <ul class="tools">
            {move || app.setup.get().map(|s| s.tools).unwrap_or_default().into_iter().map(|t| view! {
                <li class:ok=t.ok>
                    <Icon name=if t.ok { "check" } else { "close" }/>
                    <span><b>{t.name}</b>" "<small>{t.what}{if t.optional { " (optional)" } else { "" }}</small></span>
                    <span class="hidden">{if t.ok { "installed" } else { "missing" }}</span>
                </li>
            }).collect_view()}
        </ul>
        {move || {
            let can = app.setup.read().as_ref().is_some_and(|s| s.can_install);
            if !can {
                view! { <p class="muted">"On Linux, install these with the steps in docs/install.md, then reload this page."</p> }.into_any()
            } else if !app.local() {
                view! { <p class="muted">"Installing only works on the computer the bot runs on."</p> }.into_any()
            } else {
                view! {
                    <p class="muted">{if missing() { "This can take a few minutes and needs a few GB. If your computer asks for a password, type it in the bot's window." }
                        else { "Update them if songs stop playing. Stop the bot first." }}</p>
                    <Act op=op::INSTALL request=|_| Ok(Value::Null) class=if missing() { "main" } else { "" } disabled=Signal::derive(move || busy() || app.state() != "stopped")>
                        {move || if busy() { "Installing…" } else if missing() { "Install" } else { "Update" }}
                    </Act>
                }.into_any()
            }
        }}
        <Show when=busy><LogBox/></Show>
        <Note/>
    }
}

/// Why something stopped.
#[component]
pub fn Note() -> impl IntoView {
    let app = app();
    move || {
        let note = app.status.read().as_ref().map(|s| s.note.clone()).unwrap_or_default();
        (!note.is_empty()).then(|| view! { <p class="notice bad" role="alert"><Icon name="alert"/>{note}</p><LogBox/> })
    }
}

#[component]
pub fn LogBox() -> impl IntoView {
    let app = app();
    app.show_log.set(true);
    let bottom = NodeRef::<leptos::html::Pre>::new();
    Effect::new(move |_| {
        app.log.track();
        if let Some(e) = bottom.get() {
            // follow the newest line, unless someone scrolled up to read
            if e.scroll_height() - e.scroll_top() - e.client_height() < 400 {
                request_animation_frame(move || e.set_scroll_top(e.scroll_height()));
            }
        }
    });
    view! { <pre class="log" node_ref=bottom tabindex="0" aria-label="Log">{move || app.log.read().join("\n")}</pre> }
}

fn saved() -> Callback<Reply> {
    let app = app();
    Callback::new(move |_| {
        app.load_setup();
        if app.state() != "stopped" {
            app.restart.set(true);
        }
    })
}

#[component]
pub fn Token() -> impl IntoView {
    let token = RwSignal::new(String::new());
    let done = saved();
    let request = move |_| {
        let token = filled(token, "token", "the token")?;
        Ok(Change {
            token: Some(token),
            ..Default::default()
        }
        .into())
    };
    view! {
        <ol class="how">
            <li>"Open the " <Link to=PORTAL>"Discord Developer Portal"</Link> " and press " <b>"New Application"</b> "."</li>
            <li>"Open " <b>"Bot"</b> " in the menu. Turn on " <b>"Message Content Intent"</b> " and " <b>"Server Members Intent"</b> ", and save."</li>
            <li>"On the same page press " <b>"Reset Token"</b> ", copy the token and paste it here."</li>
        </ol>
        <Field label="Bot token" hint="Like a password: never show it to anyone. It's only saved in config.json on this computer.">
            <input id="token" type="password" autocomplete="off" spellcheck="false" bind:value=token/>
        </Field>
        <Act op=op::SAVE class="main" request=request done=Callback::new(move |r| { let _ = token.try_set(String::new()); done.run(r); })>"Save the token"</Act>
    }
}

#[component]
pub fn OwnerId() -> impl IntoView {
    let app = app();
    let id = RwSignal::new(app.setup.get_untracked().map(|s| s.owner_id).unwrap_or_default());
    let request = move |_| {
        Ok(Change {
            owner_id: Some(filled(id, "owner", "your user ID")?),
            ..Default::default()
        }
        .into())
    };
    view! {
        <p>"This makes you the owner, the only one who can change settings and use the owner commands. In Discord: " <b>"Settings → Advanced → Developer Mode"</b> ", then right-click your name → " <b>"Copy User ID"</b> "."</p>
        <Field label="Your Discord user ID">
            <input id="owner" inputmode="numeric" autocomplete="off" placeholder="For example 123456789012345678" bind:value=id/>
        </Field>
        <Act op=op::SAVE class="main" request=request done=saved()>"Save"</Act>
    }
}

#[component]
fn Start() -> impl IntoView {
    let app = app();
    let waiting = move || app.state() != "stopped";
    view! {
        <p>"The first start takes a few minutes, later ones only seconds."</p>
        <Act op=op::START class="main" request=|_| Ok(Value::Null) disabled=Signal::derive(waiting)>
            {move || if waiting() { "Starting…" } else { "Start the bot" }}
        </Act>
        <Show when=waiting><LogBox/></Show>
        <Note/>
    }
}

#[component]
fn Invite() -> impl IntoView {
    let app = app();
    let link = move || invite_link(&app.setup.read().as_ref().map(|s| s.app_id.clone()).unwrap_or_default());
    view! {
        <p>"Choose a server where you may add bots. This page goes on by itself when the bot has joined."</p>
        <a class="button main" href=link target="_blank" rel="noopener noreferrer">"Invite the bot"</a>
    }
}
