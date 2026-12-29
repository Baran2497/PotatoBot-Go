use gloo_timers::future::TimeoutFuture;
use leptos::{prelude::*, task::spawn_local};
use serde_json::Value;

use crate::{api::*, format::*, state::*, ui::*};

const MAX_XP: i64 = 1_000_000_000;
const MAX_LEVEL: i64 = 1_000_000_000_000;

#[component]
pub fn Members() -> impl IntoView {
    let app = app();
    app.show_log.set(false);
    view! {
        <h1>"Members"</h1>
        <Show when=move || app.online() && !app.guild.read().is_empty() fallback=|| view! { <Empty icon="power" title="Not available now" text="The bot has to be online and in a server."/> }>
            <div class="columns people" class:chosen=move || !app.member.read().is_empty()>
                <List/>
                <Detail/>
            </div>
        </Show>
    }
}

#[component]
fn List() -> impl IntoView {
    let app = app();
    let text = RwSignal::new(String::new());
    let asked = RwSignal::new(String::new());
    let list = LocalResource::new(move || {
        let request = Request {
            guild: app.guild.get(),
            text: asked.get(),
            ..Default::default()
        };
        async move { call::<crate::api::Members>(op::MEMBERS, &request.into()).await }
    });
    // another server has other members
    Effect::new(move |before: Option<String>| {
        let guild = app.guild.get();
        if before.is_some_and(|b| b != guild) {
            app.member.set(String::new());
        }
        guild
    });
    let typing = move |_| {
        spawn_local(async move {
            let now = text.get_untracked();
            TimeoutFuture::new(250).await;
            if text.try_get_untracked().as_ref() == Some(&now) {
                asked.set(now);
            }
        })
    };
    let show = move |d: crate::api::Members| {
        if d.total == 0 {
            return view! { <Empty icon="search" title="Nobody found" text="Try a part of the name, or the user ID."/> }.into_any();
        }
        let more = d.total - d.members.len() as i64;
        view! {
            <ul class="songs tall">{d.members.into_iter().map(|m| {
                let (id, mine) = (m.id.clone(), m.id.clone());
                let mut notes = vec![if m.bot { "bot".into() } else { format!("level {}", number(m.rank.level)) }];
                if m.timeout.is_some() { notes.push("timed out".into()); }
                if m.warnings > 0 { notes.push(count(m.warnings, "warning")); }
                view! {
                    <li><button type="button" class="pick" aria-pressed=move || (app.member.get() == mine).to_string() on:click=move |_| app.member.set(id.clone())>
                        <Picture src=m.avatar class="round" icon="members"/>
                        <span class="song"><b>{m.name}</b><span class="muted">{notes.join(" · ")}</span></span>
                    </button></li>
                }
            }).collect_view()}</ul>
            {(more > 0).then(|| view! { <p class="muted">{format!("And {} more. Search to find them.", number(more))}</p> })}
        }.into_any()
    };
    view! {
        <Card class="people-list">
            <input type="search" autocomplete="off" placeholder="Name or user ID" aria-label="Find a member" bind:value=text on:input=typing/>
            {move || loaded(list.get(), show)}
        </Card>
    }
}

#[component]
fn Detail() -> impl IntoView {
    let app = app();
    let again = RwSignal::new(0);
    let person = LocalResource::new(move || {
        again.track();
        let request = Request {
            guild: app.guild.get_untracked(),
            user: app.member.get(),
            ..Default::default()
        };
        async move {
            if request.user.is_empty() {
                return Ok(None);
            }
            call::<Person>(op::MEMBER, &request.into()).await.map(Some)
        }
    });
    // the forms stay as they are while the numbers next to them change
    let known = Memo::new(move |_| {
        person.get().map(|p| {
            p.map(|p| p.map(|p| (p.id, p.name, p.tag, p.avatar, p.bot, p.owner)))
                .map_err(|e| e.text)
        })
    });
    let now = Signal::derive(move || person.get().and_then(Result::ok).flatten().unwrap_or_default());
    // Discord reports some changes a moment later
    let changed = Callback::new(move |_: Reply| {
        again.try_update(|n| *n += 1);
        spawn_local(async move {
            TimeoutFuture::new(1_500).await;
            again.try_update(|n| *n += 1);
        });
    });
    move || {
        match (app.member.read().is_empty(), known.get()) {
        (true, _) => view! { <Card class="wide-only"><Empty icon="members" title="Choose a member" text="Then you see their level and what you can do."/></Card> }.into_any(),
        (_, Some(Err(text))) => view! { <Card><Back/><Empty icon="alert" title="That didn't work" text=text/></Card> }.into_any(),
        (_, Some(Ok(Some((id, name, tag, avatar, bot, owner))))) if id == app.member.get() => {
            let title = name.clone();
            let (to_moderate, to_rank) = (name.clone(), name);
            view! {
            <div class="stack">
                <Card>
                    <Back/>
                    <div class="who">
                        <Picture src=avatar class="round" icon="members"/>
                        <div><h2>{title}</h2><span class="muted">{format!("@{tag} · ID {id}")}</span></div>
                    </div>
                    <Show when=move || app.on("moderation") || app.on("filter")>
                        {let name = to_moderate.clone(); if owner {
                            view! { <p class="muted">"This is the bot's owner, who can't be moderated."</p> }.into_any()
                        } else {
                            view! { <Moderate name=name now=now changed=changed/> }.into_any()
                        }}
                    </Show>
                </Card>
                <Show when=move || app.on("ranking")>
                    {let name = to_rank.clone(); if bot {
                        view! { <Card><p class="muted">"Bots have no rank."</p></Card> }.into_any()
                    } else {
                        view! { <Rank name=name now=now changed=changed/> }.into_any()
                    }}
                </Show>
            </div>
            }.into_any()
        }
        _ => view! { <Card><Loading/></Card> }.into_any(),
    }
    }
}

#[component]
fn Back() -> impl IntoView {
    let app = app();
    view! { <button type="button" class="quiet phone-only" on:click=move |_| app.member.set(String::new())><Icon name="back"/>"All members"</button> }
}

fn about(app: App, action: &str) -> Request {
    Request {
        guild: app.guild.get_untracked(),
        user: app.member.get_untracked(),
        action: action.into(),
        ..Default::default()
    }
}

#[component]
fn Moderate(name: String, now: Signal<Person>, changed: Callback<Reply>) -> impl IntoView {
    let app = app();
    let reason = RwSignal::new(String::new());
    let minutes = RwSignal::new("10".to_string());
    let name = StoredValue::new(name);
    let why = move |action: &str| -> Result<Value, Wrong> {
        Ok(Request {
            reason: reason.get_untracked(),
            ..about(app, action)
        }
        .into())
    };
    let timed_out = Signal::derive(move || now.get().timeout.is_some());
    view! {
        <p class="muted">{move || {
            let p = now.get();
            let until = p.timeout.map(|t| format!(" · timed out until {}", String::from(js_sys::Date::new(&t.into()).to_locale_string("default", &js_sys::Object::new()))));
            format!("{}{}", count(p.warnings, "swear warning"), until.unwrap_or_default())
        }}</p>
        <Show when=move || app.on("moderation")>
            <Field label="Reason (optional)"><input maxlength="400" autocomplete="off" bind:value=reason/></Field>
            <div class="fields">
                <Field label="Time out for">
                    <select bind:value=minutes>
                        <option value="1">"1 minute"</option><option value="5">"5 minutes"</option><option value="10" selected>"10 minutes"</option><option value="60">"1 hour"</option>
                        <option value="1440">"1 day"</option><option value="10080">"1 week"</option><option value="40320">"28 days"</option>
                    </select>
                </Field>
                <Act op=op::MOD done=changed request=move |_| Ok(Request { amount: minutes.get_untracked().parse().unwrap_or(10), reason: reason.get_untracked(), ..about(app, "timeout") }.into())>"Time out"</Act>
                <Act op=op::MOD done=changed disabled=Signal::derive(move || !timed_out.get()) request=move |_| why("untimeout")>"End the timeout"</Act>
            </div>
            <div class="row">
                <Act op=op::MOD class="bad" done=changed request=move |_| why("kick")
                    ask=move |_| (format!("Kick {}?", name.get_value()), format!("They're removed from {}, but can join again with an invite.", app.guild_name()), "Kick")>"Kick"</Act>
                <Act op=op::MOD class="bad" done=changed request=move |_| why("ban")
                    ask=move |_| (format!("Ban {}?", name.get_value()), format!("They're removed from {} and can't come back until you unban them.", app.guild_name()), "Ban")>"Ban"</Act>
            </div>
        </Show>
        <Show when=move || app.on("filter")>
            <Act op=op::WARNINGS done=changed disabled=Signal::derive(move || now.get().warnings == 0) request=move |_| Ok(about(app, "").into())>"Clear swear warnings"</Act>
        </Show>
    }
}

#[component]
fn Rank(name: String, now: Signal<Person>, changed: Callback<Reply>) -> impl IntoView {
    let app = app();
    let first = now.get_untracked().rank;
    let (xp, levels) = (RwSignal::new(String::new()), RwSignal::new(String::new()));
    let (level, points) = (
        RwSignal::new(first.level.to_string()),
        RwSignal::new(first.xp.to_string()),
    );
    let speed = RwSignal::new(first.multiplier.to_string());
    let keep = RwSignal::new(true);
    let rank = Memo::new(move |_| now.get().rank);
    let part = move || {
        let r = rank.get();
        if r.needed > 0 {
            (r.xp as f64 / r.needed as f64 * 100.0).min(100.0)
        } else {
            0.0
        }
    };
    let amount = move |action: &'static str, lo: i64| {
        move |_| -> Result<Value, Wrong> {
            Ok(Request {
                amount: whole(xp, "xp", "the XP", lo, MAX_XP)?,
                ..about(app, action)
            }
            .into())
        }
    };
    let step = move |action: &'static str| {
        move |_| -> Result<Value, Wrong> {
            Ok(Request {
                amount: whole(levels, "levels", "the levels", 1, MAX_LEVEL)?,
                keep_xp: keep.get_untracked(),
                ..about(app, action)
            }
            .into())
        }
    };
    let both = move |_| {
        let level = whole(level, "level", "the level", 1, MAX_LEVEL)?;
        let xp = whole(points, "points", "the XP", 0, (needed(level) - 1).min(MAX_XP))?;
        Ok(Request {
            level,
            xp,
            ..about(app, "change")
        }
        .into())
    };
    let stat = |title: &'static str, value: Signal<String>| view! { <div><dt>{title}</dt><dd>{value}</dd></div> };
    let was = move |_| {
        let r = rank.get_untracked();
        (
            format!("Reset {name}'s rank?"),
            format!(
                "They go from level {} with {} XP back to level 1 with 0 XP. This can't be undone.",
                number(r.level),
                number(r.xp)
            ),
            "Reset",
        )
    };
    view! {
        <Card title="Level and XP">
            <dl class="stats">
                {stat("Level", Signal::derive(move || number(rank.get().level)))}
                {stat("XP", Signal::derive(move || format!("{} of {}", number(rank.get().xp), number(rank.get().needed))))}
                {stat("Place", Signal::derive(move || match rank.get().position { 0 => "none yet".into(), n => format!("#{}", number(n)) }))}
                {stat("XP speed", Signal::derive(move || format!("{}×", rank.get().multiplier)))}
            </dl>
            <div class="bar" role="progressbar" aria-label="Progress to the next level" aria-valuemin="0" aria-valuemax="100" aria-valuenow=move || (part() as i64).to_string()><i style:width=move || format!("{:.1}%", part())></i></div>
            <p class="muted">{move || format!("{} XP to level {}", number((rank.get().needed - rank.get().xp).max(0)), number(rank.get().level + 1))}</p>
            <details>
                <summary>"Change"</summary>
                <div class="fields">
                    <Field label="XP"><input id="xp" inputmode="numeric" placeholder="For example 100" bind:value=xp/></Field>
                    <Act op=op::RANK done=changed request=amount("addxp", 1)>"Add"</Act>
                    <Act op=op::RANK done=changed request=amount("removexp", 1)>"Remove"</Act>
                    <Act op=op::RANK done=changed request=amount("setxp", 0)>"Set to this"</Act>
                </div>
                <div class="fields">
                    <Field label="Levels"><input id="levels" inputmode="numeric" placeholder="For example 5" bind:value=levels/></Field>
                    <Act op=op::RANK done=changed request=step("addlevels")>"Add"</Act>
                    <Act op=op::RANK done=changed request=step("removelevels")>"Remove"</Act>
                    <Act op=op::RANK done=changed request=move |_| Ok(Request { level: whole(levels, "levels", "the level", 1, MAX_LEVEL)?, keep_xp: keep.get_untracked(), ..about(app, "setlevel") }.into())>"Set to this"</Act>
                </div>
                <label class="check"><input type="checkbox" bind:checked=keep/>"Keep the XP when the level changes"</label>
                <div class="fields">
                    <Field label="Exact level"><input id="level" inputmode="numeric" bind:value=level/></Field>
                    <Field label="and XP in it"><input id="points" inputmode="numeric" bind:value=points/></Field>
                    <Act op=op::RANK done=changed request=both>"Set both"</Act>
                </div>
                <div class="fields">
                    <Field label="XP speed" hint="1 = normal, 2 = double, 0 = none"><input id="speed" inputmode="decimal" bind:value=speed/></Field>
                    <Act op=op::RANK done=changed request=move |_| Ok(Request { multiplier: decimal(speed, "speed", "the XP speed", 100.0)?, ..about(app, "xpmultiplier") }.into())>"Set"</Act>
                </div>
                <Act op=op::RANK class="bad" done=changed ask=was request=move |_| Ok(about(app, "reset").into())>"Reset rank"</Act>
            </details>
        </Card>
    }
}
