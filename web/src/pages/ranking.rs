use leptos::prelude::*;

use crate::{api::*, format::*, state::*, ui::*};

#[component]
pub fn Ranking() -> impl IntoView {
    let app = app();
    app.show_log.set(false);
    view! {
        <h1>"Ranking"</h1>
        <Show when=move || app.online() && !app.guild.read().is_empty() fallback=|| view! { <Empty icon="power" title="Not available now" text="The bot has to be online and in a server."/> }>
            <Body/>
        </Show>
    }
}

#[component]
fn Body() -> impl IntoView {
    let app = app();
    let top = LocalResource::new(move || {
        let request = Request {
            guild: app.guild.get(),
            ..Default::default()
        };
        async move { call::<Members>(op::MEMBERS, &request.into()).await }
    });
    let speed = RwSignal::new(String::new());
    let server = LocalResource::new(move || {
        let request = Request {
            guild: app.guild.get(),
            ..Default::default()
        };
        async move { call::<Server>(op::SERVER, &request.into()).await }
    });
    Effect::new(move |_| {
        if let Some(Ok(s)) = server.get() {
            speed.set(s.multiplier.to_string());
        }
    });
    let random = RwSignal::new("5".to_string());
    let about = move |action: &str| Request {
        guild: app.guild.get_untracked(),
        action: action.into(),
        ..Default::default()
    };
    let changed = Callback::new(move |_: Reply| top.refetch());
    let show = move |d: Members| {
        let people: Vec<Person> = d.members.into_iter().filter(|m| !m.bot).take(10).collect();
        view! { <ol class="songs">{people.into_iter().enumerate().map(|(i, m)| view! {
            <li><a class="pick" href="#members" on:click=move |_| app.member.set(m.id.clone())>
                <span class="muted">{i + 1}</span><Picture src=m.avatar class="round" icon="members"/>
                <span class="song"><b>{m.name}</b><span class="muted">{format!("level {} · {} XP", number(m.rank.level), number(m.rank.xp))}</span></span>
            </a></li>
        }).collect_view()}</ol> }
    };
    view! {
        <div class="grid">
            <Card title="Highest levels">
                {move || loaded(top.get(), show)}
                <p class="muted">"Choose someone to change their level or XP."</p>
            </Card>
            <Card title="For everyone in this server">
                <div class="fields">
                    <Field label="XP speed" hint="1 = normal, 2 = double, 0 = none"><input id="speed" inputmode="decimal" bind:value=speed/></Field>
                    <Act op=op::SERVERRANK done=changed request=move |_| Ok(Request { multiplier: decimal(speed, "speed", "the XP speed", 100.0)?, ..about("serverxp") }.into())>"Set"</Act>
                </div>
                <div class="fields">
                    <Field label="Give random XP, up to"><input id="random" inputmode="numeric" bind:value=random/></Field>
                    <Act op=op::SERVERRANK done=changed request=move |_| Ok(Request { amount: whole(random, "random", "the most XP", 1, 1_000_000)?, ..about("giverandom") }.into())
                        ask=move |_| ("Give everyone XP?".into(), format!("Every member of {} gets a random amount, up to {} XP.", app.guild_name(), random.get_untracked()), "Give XP")>"Give"</Act>
                </div>
                <div class="row">
                    <Act op=op::SERVERRANK done=changed request=move |_| Ok(about("registerall").into())>"Add all members to the ranking"</Act>
                    <Act op=op::SERVERRANK class="bad" done=changed request=move |_| Ok(about("resetall").into())
                        ask=move |_| ("Reset everyone's rank?".into(), format!("EVERY member of {} goes back to level 1 with 0 XP. This can't be undone.", app.guild_name()), "Reset everyone")>"Reset everyone"</Act>
                </div>
            </Card>
        </div>
    }
}
