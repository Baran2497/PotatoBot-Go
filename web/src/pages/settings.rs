use leptos::{prelude::*, task::spawn_local};
use serde_json::Value;

use super::guide::{Install, OwnerId, Token, invite_link};
use crate::{api::*, state::*, ui::*};

#[component]
pub fn Settings() -> impl IntoView {
    let app = app();
    app.show_log.set(false);
    app.load_setup();
    let ready = Memo::new(move |_| app.setup.read().is_some());
    // a memo, so the forms aren't rebuilt while someone types
    let mistake = Memo::new(move |_| {
        app.setup
            .read()
            .as_ref()
            .map(|s| s.error.clone())
            .filter(|e| !e.is_empty())
    });
    view! {
        <h1>"Settings"</h1>
        <Show when=move || ready.get() fallback=Loading>
            {move || match mistake.get() {
                Some(text) => view! { <p class="notice bad" role="alert"><Icon name="alert"/>{text}</p> }.into_any(),
                None => view! { <Body/> }.into_any(),
            }}
        </Show>
    }
}

/// What to do after something was saved.
fn saved(app: App) -> Callback<Reply> {
    Callback::new(move |_| {
        if app.state() != "stopped" {
            app.restart.set(true);
        }
        app.load_setup();
        spawn_local(async move {
            if let Ok(hello) = call::<Hello>(op::HELLO, &Value::Null).await {
                app.hello.set(Some(hello)); // the name may be new
            }
        });
    })
}

#[component]
fn Body() -> impl IntoView {
    let app = app();
    let s = app.setup.get_untracked().unwrap_or_default();
    let done = saved(app);
    let text = |t: &str| RwSignal::new(t.to_string());
    let (name, emoji, link, fact, color) = (
        text(&s.name),
        text(&s.emoji),
        text(&s.link),
        text(&s.fact),
        text(&s.color),
    );
    let look = move |_| {
        Ok(Change {
            name: Some(filled(name, "name", "a name")?),
            emoji: Some(emoji.get_untracked()),
            link: Some(link.get_untracked()),
            fact: Some(fact.get_untracked()),
            color: Some(color.get_untracked()),
            ..Default::default()
        }
        .into())
    };
    let (punishment, warnings, minutes) = (
        text(&s.punishment),
        text(&s.max_warnings.to_string()),
        text(&s.timeout_minutes.to_string()),
    );
    let filter = move |_| {
        Ok(Change {
            punishment: Some(punishment.get_untracked()),
            max_warnings: Some(whole(warnings, "warnings", "the warnings", 1, 100)?),
            timeout_minutes: Some(whole(minutes, "minutes", "the minutes", 1, 40320)?),
            ..Default::default()
        }
        .into())
    };
    // a switch saves itself
    let save = move |change: Change| {
        spawn_local(async move {
            match call::<Reply>(op::SAVE, &change.into()).await {
                Ok(reply) => {
                    app.toast(reply.text.clone(), false);
                    done.run(reply);
                }
                Err(e) => {
                    app.failed(e);
                    app.load_setup();
                }
            }
        })
    };
    let features = Memo::new(move |_| {
        app.setup
            .read()
            .as_ref()
            .map(|s| s.features.clone())
            .unwrap_or_default()
    });
    let tunnel = Memo::new(move |_| app.setup.read().as_ref().is_some_and(|s| s.tunnel));
    let address = move || {
        app.status
            .read()
            .as_ref()
            .map(|s| s.address.clone())
            .filter(|a| !a.is_empty())
    };
    view! {
        <div class="grid">
            <Card title="What the bot does">
                <p class="muted">"Something that's off has no commands in Discord and does nothing."</p>
                {move || features.get().into_iter().map(|f| {
                    let id = f.id.clone();
                    view! { <Toggle title=f.title text=f.what on=Signal::stored(f.on) change=move |on| save(Change { features: Some([(id.clone(), on)].into()), ..Default::default() })/> }
                }).collect_view()}
            </Card>
            <Card title="Make it yours">
                <div class="fields">
                    <Field label="Name"><input id="name" maxlength="40" autocomplete="off" bind:value=name/></Field>
                    <Field label="Emoji"><input class="short" maxlength="16" autocomplete="off" bind:value=emoji/></Field>
                    <Field label="Message colour"><input type="color" bind:value=color/></Field>
                </div>
                <Field label="Link" hint="Your website, or where the code is."><input inputmode="url" maxlength="300" autocomplete="off" bind:value=link/></Field>
                <Field label="What /facts says" hint="Empty: the command isn't there."><input maxlength="1000" autocomplete="off" bind:value=fact/></Field>
                <Act op=op::SAVE class="main" request=look done=done>"Save"</Act>
                <p class="muted">"The bot's name and picture in Discord are changed in the Developer Portal."</p>
            </Card>
            <Show when=move || app.on("filter")>
                <Card title="Swear filter">
                    <div class="fields">
                        <Field label="Warnings before a punishment"><input id="warnings" inputmode="numeric" bind:value=warnings/></Field>
                        <Field label="Then"><select bind:value=punishment><option value="kick">"kick them"</option><option value="timeout">"time them out"</option><option value="ban">"ban them"</option><option value="none">"only warn"</option></select></Field>
                        <Show when=move || punishment.get() == "timeout"><Field label="For how many minutes"><input id="minutes" inputmode="numeric" bind:value=minutes/></Field></Show>
                    </div>
                    <Act op=op::SAVE class="main" request=filter done=done>"Save"</Act>
                </Card>
            </Show>
            <Card title="Dashboard">
                <Toggle title="Open it from anywhere" text="Through a free Cloudflare address, which is a new one after every start. Off: only on the bot's computer." on=tunnel
                    change=move |on| if on || app.local() { save(Change { tunnel: Some(on), ..Default::default() }) } else {
                        app.question.set(Some(Question { title: "Close the dashboard to the internet?".into(), text: "You're using it from elsewhere, so you lose the connection at once. You can only turn this on again at the bot's computer.".into(), yes: "Close it",
                            run: Callback::new(move |_| save(Change { tunnel: Some(false), ..Default::default() })) }));
                        app.load_setup();
                    }/>
                {move || address().map(|a| view! { <p>"Its address now: " <Link to=a.clone()>{a.clone()}</Link></p> })}
                <p class="muted">"People log in with the link from " <code>"/panel"</code> "."</p>
                <div class="row">
                    <Act op=op::LOGOUT_ALL class="bad" request=|_| Ok(Value::Null) ask=|_| ("Log everyone else out?".into(), "Everybody except you needs a new link from /panel. Links that weren't used yet stop working.".into(), "Log them out")>"Log everyone else out"</Act>
                </div>
            </Card>
            <Card title="Token and owner">
                <Show when=move || app.local() fallback=|| view! { <p class="muted">"To protect your bot, these can only be changed on the computer it runs on."</p> }>
                    <details><summary>"Change the bot token"</summary><Token/></details>
                    <details><summary>"Change the owner"</summary><OwnerId/></details>
                </Show>
                <a class="button" href=invite_link(&s.app_id) target="_blank" rel="noopener noreferrer">"Invite the bot to a server"</a>
            </Card>
            <Card title="Programs the bot needs"><Install/></Card>
        </div>
        <Show when=move || app.local()>
            <Act op=op::QUIT class="bad" request=|_| Ok(Value::Null) done=move |_| app.closed.set(true) ask=|_| ("Close everything?".into(), "The bot stops and goes offline, and this dashboard closes.".into(), "Close")>
                <Icon name="power"/>"Close the bot and the dashboard"
            </Act>
        </Show>
    }
}
