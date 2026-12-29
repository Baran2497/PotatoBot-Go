use leptos::prelude::*;
use serde_json::Value;

use crate::{api::*, state::*, ui::*};

#[component]
pub fn Moderation() -> impl IntoView {
    let app = app();
    app.show_log.set(false);
    let server = LocalResource::new(move || {
        let request = Request {
            guild: app.guild.get(),
            ..Default::default()
        };
        async move { call::<Server>(op::SERVER, &request.into()).await }
    });
    let changed = Callback::new(move |_: Reply| server.refetch());
    // each part only changes when its own data does, so what's typed stays
    let channels = Memo::new(move |_| server.get().map(|s| s.map(|s| s.channels)));
    let locked = Memo::new(move |_| server.get().and_then(Result::ok).map(|s| s.lockdown));
    let words = Memo::new(move |_| {
        server
            .get()
            .and_then(Result::ok)
            .map(|s| (s.block, s.allow))
            .unwrap_or_default()
    });
    view! {
        <h1>"Moderation"</h1>
        <Show when=move || app.online() && !app.guild.read().is_empty() fallback=|| view! { <Empty icon="power" title="Not available now" text="The bot has to be online and in a server."/> }>
            <p class="muted">"To kick, ban or time out someone, open them on the " <a href="#members">"Members"</a> " page."</p>
            <div class="grid">
                <Show when=move || app.on("moderation")>
                    <Card title="Channels">{move || loaded(channels.get(), |c| view! { <Channel channels=c/> })}</Card>
                    <div class="stack">
                        <Card title="Lockdown">
                            {move || match locked.get() {
                                None => view! { <Loading/> }.into_any(),
                                Some(true) => view! {
                                    <p class="notice bad"><Icon name="alert"/>"The server is on lockdown: only the owner and admins can type."</p>
                                    <Act op=op::LOCKDOWN class="main" done=changed request=move |_| Ok(Request { guild: app.guild.get_untracked(), ..Default::default() }.into())>"End the lockdown"</Act>
                                }.into_any(),
                                Some(false) => view! {
                                    <p>"In an emergency: stops everyone except the owner and admins from typing, in every channel."</p>
                                    <Act op=op::LOCKDOWN class="bad" done=changed request=move |_| Ok(Request { guild: app.guild.get_untracked(), on: true, ..Default::default() }.into())
                                        ask=move |_| ("Start a lockdown?".into(), format!("Only the owner and admins can type in {} until you end it.", app.guild_name()), "Start the lockdown")>"Start a lockdown"</Act>
                                }.into_any(),
                            }}
                        </Card>
                        <Bans/>
                    </div>
                </Show>
                <Show when=move || app.on("filter")><Words words=words changed=changed/></Show>
            </div>
        </Show>
    }
}

#[component]
fn Channel(channels: Vec<Named>) -> impl IntoView {
    let app = app();
    let channel = RwSignal::new(channels.first().map(|c| c.id.clone()).unwrap_or_default());
    let (text, seconds, messages) = (
        RwSignal::new(String::new()),
        RwSignal::new("0".to_string()),
        RwSignal::new("10".to_string()),
    );
    let about = move |action: &str| Request {
        guild: app.guild.get_untracked(),
        channel: channel.get_untracked(),
        action: action.into(),
        ..Default::default()
    };
    let names = channels.clone();
    let name = move || {
        names
            .iter()
            .find(|c| c.id == channel.get_untracked())
            .map(|c| format!("#{}", c.name))
            .unwrap_or_default()
    };
    view! {
        <Field label="Channel">
            <select bind:value=channel>{channels.into_iter().map(|c| view! { <option value=c.id>{if c.note.is_empty() { format!("#{}", c.name) } else { format!("🔊 {}", c.name) }}</option> }).collect_view()}</select>
        </Field>
        <Field label="Write as the bot"><textarea id="say" rows="3" maxlength="2000" bind:value=text></textarea></Field>
        <Act op=op::MOD class="main" done=move |_| { let _ = text.try_set(String::new()); } request=move |_| Ok(Request { text: filled(text, "say", "a message")?, ..about("say") }.into())>"Send"</Act>
        <h3>"Who can type"</h3>
        <div class="row">
            <Act op=op::MOD request=move |_| Ok(about("lock").into())>"Lock the channel"</Act>
            <Act op=op::MOD request=move |_| Ok(about("unlock").into())>"Unlock it"</Act>
        </div>
        <h3>"Slow down and clean up"</h3>
        <div class="fields">
            <Field label="Seconds between messages" hint="0 = no waiting"><input id="seconds" inputmode="numeric" bind:value=seconds/></Field>
            <Act op=op::MOD request=move |_| Ok(Request { amount: whole(seconds, "seconds", "the seconds", 0, 21600)?, ..about("slowmode") }.into())>"Set slowmode"</Act>
        </div>
        <div class="fields">
            <Field label="Newest messages to delete" hint="Up to 100"><input id="messages" inputmode="numeric" bind:value=messages/></Field>
            <Act op=op::MOD class="bad" request=move |_| Ok(Request { amount: whole(messages, "messages", "the number of messages", 1, 100)?, ..about("purge") }.into())
                ask=move |_| ("Delete messages?".into(), format!("The newest {} message(s) in {} are deleted. This can't be undone.", messages.get_untracked(), name()), "Delete")>"Delete"</Act>
        </div>
    }
}

#[component]
fn Words(words: Memo<(Vec<String>, Vec<String>)>, changed: Callback<Reply>) -> impl IntoView {
    let app = app();
    let word = RwSignal::new(String::new());
    let send = move |action: &'static str| {
        move |_| -> Result<Value, Wrong> {
            Ok(Request {
                guild: app.guild.get_untracked(),
                action: action.into(),
                text: filled(word, "word", "a word")?,
                ..Default::default()
            }
            .into())
        }
    };
    let added = move |r: Reply| {
        let _ = word.try_set(String::new());
        changed.run(r);
    };
    let list = move |all: Vec<String>, note: &'static str| {
        all.into_iter().map(|w| {
        let text = w.clone();
        view! { <li><span class="grow">{w.clone()}</span><span class="tag">{note}</span>
            <Act op=op::FILTER class="icon" label=format!("Remove {w}") done=changed request=move |_| Ok(Request { guild: app.guild.get_untracked(), action: "remove".into(), text: text.clone(), ..Default::default() }.into())><Icon name="trash"/></Act></li> }
    }).collect_view()
    };
    view! {
        <Card title="Swear filter words">
            <p class="muted">"The bot knows many swear words already. Add your own, or allow one it shouldn't remove."</p>
            <div class="fields">
                <Field label="Word"><input id="word" maxlength="100" autocomplete="off" bind:value=word/></Field>
                <Act op=op::FILTER done=added request=send("block")>"Block"</Act>
                <Act op=op::FILTER done=added request=send("allow")>"Allow"</Act>
            </div>
            <ul class="list tall">{move || { let (block, allow) = words.get(); (list(block, "blocked"), list(allow, "allowed")) }}</ul>
        </Card>
    }
}

#[component]
fn Bans() -> impl IntoView {
    let app = app();
    let bans = LocalResource::new(move || {
        let request = Request {
            guild: app.guild.get(),
            ..Default::default()
        };
        async move { call::<Vec<Named>>(op::BANS, &request.into()).await }
    });
    let show = move |all: Vec<Named>| {
        if all.is_empty() {
            view! { <p class="muted">"Nobody is banned."</p> }.into_any()
        } else {
            view! { <ul class="songs tall">{all.into_iter().map(|u| {
            let id = u.id.clone();
            view! { <li><Picture src=u.icon class="round" icon="members"/><span class="song"><b>{u.name}</b><span class="muted">{u.note}</span></span>
                <Act op=op::MOD done=move |_| bans.refetch() request=move |_| Ok(Request { guild: app.guild.get_untracked(), user: id.clone(), action: "unban".into(), ..Default::default() }.into())>"Unban"</Act></li> }
        }).collect_view()}</ul> }.into_any()
        }
    };
    view! { <Card title="Banned members">{move || loaded(bans.get(), show)}</Card> }
}
