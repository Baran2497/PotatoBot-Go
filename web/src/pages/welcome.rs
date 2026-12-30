use leptos::prelude::*;

use crate::{api::*, format::welcome, state::*, ui::*};

#[component]
pub fn Welcome() -> impl IntoView {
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
    let greeting = Memo::new(move |_| server.get().map(|s| s.map(|s| (s.greeting, s.channels, s.members))));
    let role = Memo::new(move |_| server.get().map(|s| s.map(|s| (s.new_role, s.roles))));
    let menu = Memo::new(move |_| server.get().map(|s| s.map(|s| (s.role_menu, s.channels, s.roles))));
    let problems = Memo::new(move |_| {
        let found = server.get().and_then(Result::ok);
        found.map(|s| (s.welcome_problems, s.menu_problems)).unwrap_or_default()
    });
    view! {
        <h1>"Welcome and roles"</h1>
        <Show when=move || app.online() && !app.guild.read().is_empty() fallback=|| view! { <Empty icon="power" title="Not available now" text="The bot has to be online and in a server."/> }>
            <div class="grid">
                <Show when=move || app.on("welcome")>
                    <Card title="New members">
                        {move || view! { <Problems list=problems.get().0/> }}
                        {move || loaded(greeting.get(), |(greeting, channels, members)| view! { <Message greeting=greeting channels=channels members=members changed=changed/> })}
                        <h3>"Role"</h3>
                        {move || loaded(role.get(), |(chosen, roles)| view! { <NewRole chosen=chosen roles=roles changed=changed/> })}
                    </Card>
                </Show>
                <Show when=move || app.on("roles")>
                    <Card title="Pick-your-own roles">
                        {move || view! { <Problems list=problems.get().1/> }}
                        {move || loaded(menu.get(), |(menu, channels, roles)| view! { <Menu menu=menu channels=channels roles=roles changed=changed/> })}
                    </Card>
                </Show>
            </div>
        </Show>
    }
}

/// A channel that's still there, or none.
fn known(channels: &[Named], id: String) -> RwSignal<String> {
    RwSignal::new(if channels.iter().any(|c| c.id == id) {
        id
    } else {
        String::new()
    })
}

#[component]
fn Message(greeting: Option<Greeting>, channels: Vec<Named>, members: i64, changed: Callback<Reply>) -> impl IntoView {
    let app = app();
    let never = greeting.is_none();
    let old = greeting.unwrap_or(Greeting {
        text: "Welcome to {server}, {user}! You're member number {members}.".into(),
        ..Default::default()
    });
    let (on, text) = (RwSignal::new(old.on), RwSignal::new(old.text));
    let channel = known(&channels, old.channel);
    view! {
        <Toggle on=on change=move |v| on.set(v) title="Welcome message" text="Greets everyone who joins the server."/>
        {never.then(|| view! { <p class="muted">"Until you save something here, new members are greeted in the channel called member-log, if there is one."</p> })}
        <Field label="Channel">
            <select id="welcome-channel" bind:value=channel><option value="">"Choose a channel"</option>{channel_options(channels)}</select>
        </Field>
        <Field label="Message" hint="{user} is the new member, {server} the server's name, {members} how many people are in it.">
            <textarea id="welcome-text" rows="3" maxlength="2000" bind:value=text></textarea>
        </Field>
        <div class="field"><span>"Preview"</span><p class="preview">{move || welcome(&text.read(), &app.guild_name(), members)}</p></div>
        <Act op=op::WELCOME class="main" done=changed request=move |_| {
            let on = on.get_untracked();
            if on {
                filled(channel, "welcome-channel", "a channel")?;
                filled(text, "welcome-text", "a message")?;
            }
            Ok(Request { guild: app.guild.get_untracked(), action: "message".into(), on, channel: channel.get_untracked(), text: text.get_untracked(), ..Default::default() }.into())
        }>"Save the message"</Act>
    }
}

#[component]
fn NewRole(chosen: String, roles: Vec<Role>, changed: Callback<Reply>) -> impl IntoView {
    let app = app();
    let options = roles.iter().filter(|r| r.refused.is_empty() || r.id == chosen).cloned();
    let options = options
        .map(|r| view! { <option value=r.id>{r.name}</option> })
        .collect_view();
    let role = RwSignal::new(if roles.iter().any(|r| r.id == chosen) {
        chosen
    } else {
        String::new()
    });
    view! {
        <div class="fields">
            <Field label="Role for new members" hint="If the server has rules to accept, they get it after that.">
                <select bind:value=role><option value="">"None"</option>{options}</select>
            </Field>
            <Act op=op::WELCOME done=changed request=move |_| Ok(Request { guild: app.guild.get_untracked(), action: "role".into(), entry: role.get_untracked(), ..Default::default() }.into())>"Save"</Act>
        </div>
        <Refused roles=roles/>
    }
}

/// The message with a button for each role.
#[component]
fn Menu(menu: Option<RoleMenu>, channels: Vec<Named>, roles: Vec<Role>, changed: Callback<Reply>) -> impl IntoView {
    let app = app();
    let posted = menu.is_some();
    let old = menu.unwrap_or(RoleMenu {
        text: "Pick your roles:".into(),
        ..Default::default()
    });
    let (text, channel) = (RwSignal::new(old.text), known(&channels, old.channel));
    let shown = roles
        .iter()
        .filter(|r| r.refused.is_empty() || old.roles.contains(&r.id));
    let shown: Vec<_> = shown
        .map(|r| (r.clone(), RwSignal::new(old.roles.contains(&r.id))))
        .collect();
    let boxes = shown.clone();
    let picked = move || {
        boxes
            .iter()
            .filter(|(_, on)| on.get())
            .map(|(r, _)| r.id.clone())
            .collect::<Vec<_>>()
    };
    let count = picked.clone();
    let none = shown.is_empty();
    view! {
        <p class="muted">"The bot posts a message with a button for each role. People press one to get the role, and again to remove it."</p>
        <Field label="Channel">
            <select id="menu-channel" bind:value=channel><option value="">"Choose a channel"</option>{channel_options(channels)}</select>
        </Field>
        <Field label="Text"><textarea id="menu-text" rows="2" maxlength="1000" bind:value=text></textarea></Field>
        <fieldset class="field">
            <legend>{move || format!("Roles ({} of at most 25)", count().len())}</legend>
            {none.then(|| view! { <p class="muted">"There's no role the bot can give people yet."</p> })}
            <div class="tall">{shown.into_iter().map(|(r, on)| view! {
                <label class="check"><input type="checkbox" bind:checked=on/><span class="grow">{r.name}</span></label>
            }).collect_view()}</div>
        </fieldset>
        <Refused roles=roles/>
        <div class="row">
            <Act op=op::ROLEMENU class="main" done=changed request=move |_| {
                Ok(Request { guild: app.guild.get_untracked(), action: "save".into(), channel: filled(channel, "menu-channel", "a channel")?, text: filled(text, "menu-text", "a text")?, roles: untrack(&picked), ..Default::default() }.into())
            }>{if posted { "Save the changes" } else { "Post the message" }}</Act>
            {posted.then(|| view! {
                <Act op=op::ROLEMENU class="bad" done=changed request=move |_| Ok(Request { guild: app.guild.get_untracked(), action: "remove".into(), ..Default::default() }.into())
                    ask=move |_| ("Remove the message?".into(), "It's deleted on Discord. Everyone keeps the roles they picked.".into(), "Remove")>"Remove it"</Act>
            })}
        </div>
        {posted.then(|| view! { <p class="muted">"If the message was deleted on Discord, save again to post a new one."</p> })}
    }
}
