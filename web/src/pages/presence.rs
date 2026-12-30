use leptos::prelude::*;
use serde_json::Value;
use wasm_bindgen::JsCast;

use crate::{api::*, format::*, state::*, ui::*};

const STATUS: [(&str, &str); 4] = [
    ("online", "Online"),
    ("idle", "Idle"),
    ("dnd", "Do Not Disturb"),
    ("invisible", "Invisible"),
];
/// An activity's kind, how Discord writes it, its name here, and an example.
const KINDS: [(&str, &str, &str, &str); 7] = [
    ("playing", "Playing", "Playing", "Minecraft"),
    ("streaming", "Streaming", "Streaming", "PotatoTV"),
    ("listening", "Listening to", "Listening to", "music"),
    ("watching", "Watching", "Watching", "over {members} members"),
    ("competing", "Competing in", "Competing in", "tournaments"),
    ("custom", "", "Custom status", "Helping people"),
    ("none", "", "No activity", ""),
];

fn status_name(id: &str) -> &'static str {
    STATUS.iter().find(|s| s.0 == id).map_or("", |s| s.1)
}

fn verb(kind: &str) -> &'static str {
    KINDS.iter().find(|k| k.0 == kind).map_or("", |k| k.1)
}

fn describe(a: &Activity) -> String {
    if a.kind == "none" {
        "No activity".into()
    } else {
        format!("{} {}", verb(&a.kind), a.text).trim().into()
    }
}

/// What the form is changing: the presence itself, or a preset.
#[derive(Clone, Copy)]
struct Form {
    status: RwSignal<String>,
    kind: RwSignal<String>,
    text: RwSignal<String>,
    link: RwSignal<String>,
    name: RwSignal<String>,
    preset: RwSignal<String>,
}

impl Form {
    fn fill(self, status: &str, a: &Activity) {
        self.status.set(status.into());
        self.kind.set(a.kind.clone());
        self.text.set(a.text.clone());
        self.link.set(a.link.clone());
    }
    fn saved(self, p: &Presence) {
        self.preset.set(String::new());
        self.name.set(String::new());
        self.fill(&p.status, &p.activity);
    }
    fn read(self, action: &str) -> Result<Request, Wrong> {
        let kind = self.kind.get_untracked();
        let text = if kind == "none" {
            String::new()
        } else {
            filled(self.text, "activity", "the text")?
        };
        let link = if kind == "streaming" {
            filled(self.link, "stream", "the streaming link")?
        } else {
            String::new()
        };
        Ok(Request {
            action: action.into(),
            status: self.status.get_untracked(),
            kind,
            text,
            link,
            name: self.name.get_untracked(),
            entry: self.preset.get_untracked(),
            ..Default::default()
        })
    }
}

fn simple(action: &str) -> Request {
    Request {
        action: action.into(),
        ..Default::default()
    }
}

#[component]
pub fn PresencePage() -> impl IntoView {
    let app = app();
    app.show_log.set(false);
    let new = || RwSignal::new(String::new());
    let form = Form {
        status: new(),
        kind: new(),
        text: new(),
        link: new(),
        name: new(),
        preset: new(),
    };
    let ready = Memo::new(move |_| app.presence.read().is_some());
    Effect::new(move |_| {
        if ready.get()
            && let Some(p) = app.presence.get_untracked()
        {
            form.saved(&p);
        }
    });
    view! {
        <h1>"Presence"</h1>
        <p class="muted">"What people see next to the bot's name in Discord, the same in every server. You can change it while the bot is off, too."</p>
        <Show when=move || ready.get() fallback=Loading>
            <div class="columns">
                <Editor form=form/>
                <div class="stack"><Now/><Preview form=form/></div>
            </div>
            <Rotate form=form/>
        </Show>
    }
}

#[component]
fn Now() -> impl IntoView {
    let app = app();
    view! {
        <Card title="On Discord now">{move || {
            let p = app.presence.get().unwrap_or_default();
            let Some(now) = p.now else {
                let presets = p.presets.iter().filter(|x| x.on).count();
                let what = match presets {
                    0 => describe(&p.activity),
                    _ if !p.rotation.on => describe(&p.activity),
                    1 => "1 preset from the rotation".into(),
                    n => format!("{n} presets, taking turns"),
                };
                return view! { <p>"The bot is off. It will show: " <b>{status_name(&p.status)} ", " {what}</b></p> }.into_any();
            };
            let Some(active) = now.active else { return view! { <p>"Connecting…"</p> }.into_any() };
            let left = if now.paused { now.next_in } else { (now.next_in - ((app.now.get() - app.presence_at.get()) / 1000.0) as i64).max(0) };
            let notes = [
                if !now.error.is_empty() { format!("Couldn't change it, trying again: {}", now.error) } else if now.waiting { "Discord allows 5 changes in 20 seconds. The newest one follows in a moment.".into() } else { String::new() },
                if !now.name.is_empty() { format!("Preset “{}”", now.name) } else { String::new() },
                if !now.rotates { String::new() } else if now.paused { format!("Paused, {} left", clock(left)) } else { format!("Next one in {}", clock(left)) },
            ];
            view! {
                <p><span class=format!("dot {}", now.status) aria-hidden="true"></span>" "<b>{status_name(&now.status)}</b>": "{describe(&active)}</p>
                {notes.into_iter().filter(|n| !n.is_empty()).map(|n| view! { <p class="muted">{n}</p> }).collect_view()}
            }.into_any()
        }}</Card>
    }
}

#[component]
fn Preview(form: Form) -> impl IntoView {
    let app = app();
    let bot = move || app.presence.read().as_ref().and_then(|p| p.bot.clone());
    let icon = Memo::new(move |_| bot().map(|b| b.icon).unwrap_or_default());
    let text = move || {
        let p = app.presence.get().unwrap_or_default();
        // while the bot is off: the names, instead of made-up numbers
        let values = p.now.map(|n| n.values).unwrap_or_default();
        resolve(&form.text.get(), &values, p.max_text.max(1) as usize)
    };
    view! {
        <Card title="Preview">
            <div class="profile" class:faded=move || form.status.get() == "invisible">
                <span class="face">{move || view! { <Picture src=icon.get() class="round" icon="badge"/> }}<i class=move || format!("dot {}", if form.kind.get() == "streaming" { "streaming".into() } else { form.status.get() })></i></span>
                <div>
                    <b>{move || bot().map(|b| b.name).or(app.hello.read().as_ref().map(|h| h.name.clone()))}</b>
                    <Show when=move || form.kind.get() != "none"><p>{move || verb(&form.kind.get())}" "<b>{text}</b></p></Show>
                    <span class="muted">{move || status_name(&form.status.get())}</span>
                </div>
            </div>
            <p class="muted">{move || if form.status.get() == "invisible" { "Invisible: people see the bot as offline, without its activity." } else { "Not sent until you save it." }}</p>
        </Card>
    }
}

#[component]
fn Editor(form: Form) -> impl IntoView {
    let app = app();
    let editing = move || !form.preset.read().is_empty();
    let most = move || app.presence.read().as_ref().map_or(128, |p| p.max_text);
    let input = NodeRef::<leptos::html::Input>::new();
    // adds {name} where the cursor is
    let insert = move |name: &str| {
        let Some(e) = input.get_untracked() else { return };
        let at = e.selection_start().ok().flatten().unwrap_or(u32::MAX) as usize;
        let units: Vec<u16> = e.value().encode_utf16().collect();
        let at = at.min(units.len());
        let text = format!(
            "{}{{{name}}}{}",
            String::from_utf16_lossy(&units[..at]),
            String::from_utf16_lossy(&units[at..])
        );
        form.text.set(text);
        let _ = e.unchecked_into::<web_sys::HtmlElement>().focus();
    };
    let again = Callback::new(move |_: Reply| {
        if let Some(p) = app.presence.get_untracked() {
            form.saved(&p)
        }
    });
    // the form keeps what was saved; the live connection brings the rest
    let kept = Callback::new(move |_: Reply| {
        form.preset.set(String::new());
        form.name.set(String::new());
    });
    let emptied = move |status: Option<&'static str>| {
        Callback::new(move |_: Reply| {
            let status = status.map(String::from).unwrap_or(form.status.get_untracked());
            form.fill(
                &status,
                &Activity {
                    kind: "none".into(),
                    ..Default::default()
                },
            );
        })
    };
    view! {
        <section class="card">
            <h2>{move || if editing() { format!("Edit the preset “{}”", form.name.get()) } else { "Change it".into() }}</h2>
            <div class="fields">
                <Show when=move || !editing()>
                    <Field label="Status"><select bind:value=form.status>{STATUS.map(|s| view! { <option value=s.0>{s.1}</option> })}</select></Field>
                </Show>
                <Field label="Activity"><select bind:value=form.kind>{KINDS.map(|k| view! { <option value=k.0>{k.2}</option> })}</select></Field>
            </div>
            <Show when=move || form.kind.get() != "none">
                <label class="field"><span>"Text " <small>{move || format!("{}/{}", length(form.text.read().trim()), most())}</small></span>
                    <input id="activity" autocomplete="off" node_ref=input bind:value=form.text
                        placeholder=move || KINDS.iter().find(|k| k.0 == form.kind.get()).map_or(String::new(), |k| format!("For example {}", k.3))/>
                </label>
                <p class="muted">"Add a number that keeps itself up to date:"</p>
                <div class="chips">{app.presence.get_untracked().unwrap_or_default().variables.into_iter().map(|v| {
                    let (name, key) = (v.name.clone(), v.name.clone());
                    let value = move || app.presence.read().as_ref().and_then(|p| p.now.as_ref()?.values.get(&key).cloned());
                    view! { <button type="button" title=v.what aria-label=format!("Add {}", v.name) on:click=move |_| insert(&name)>{v.name.clone()}<small>{value}</small></button> }
                }).collect_view()}</div>
            </Show>
            <Show when=move || form.kind.get() == "streaming">
                <Field label="Streaming link" hint="Discord only accepts Twitch and YouTube."><input id="stream" inputmode="url" maxlength="400" autocomplete="off" placeholder="https://www.twitch.tv/yourname" bind:value=form.link/></Field>
            </Show>
            <Show when=move || !editing()>
                <div class="row">
                    <Act op=op::PRESENCE class="main" request=move |_| Ok(form.read("apply")?.into())>"Save and show"</Act>
                    <Act op=op::PRESENCE done=emptied(None) request=|_| Ok(simple("clear").into())>"Clear the activity"</Act>
                    <Act op=op::PRESENCE class="bad" done=emptied(Some("online")) request=|_| Ok(simple("reset").into())
                        ask=|_| ("Reset the presence?".into(), "The bot goes back to Online without an activity, and the rotation is turned off. Your presets stay.".into(), "Reset")>"Reset"</Act>
                </div>
            </Show>
            <div class="fields">
                <Field label="Preset name (optional)"><input maxlength="50" autocomplete="off" bind:value=form.name/></Field>
                <Act op=op::PRESENCE request=move |_| Ok(form.read("preset")?.into()) done=move |r| if form.preset.get_untracked().is_empty() { kept.run(r) } else { again.run(r) }>{move || if editing() { "Save the preset" } else { "Save as a preset" }}</Act>
                <Show when=editing><button type="button" on:click=move |_| again.run(Reply::default())>"Cancel"</button></Show>
            </div>
        </section>
    }
}

#[component]
fn Rotate(form: Form) -> impl IntoView {
    let app = app();
    let rotation = Memo::new(move |_| {
        app.presence
            .read()
            .as_ref()
            .map(|p| p.rotation.clone())
            .unwrap_or_default()
    });
    let presets = Memo::new(move |_| {
        app.presence
            .read()
            .as_ref()
            .map(|p| p.presets.clone())
            .unwrap_or_default()
    });
    let showing = Memo::new(move |_| {
        app.presence
            .read()
            .as_ref()
            .and_then(|p| p.now.as_ref().map(|n| n.preset.clone()))
            .unwrap_or_default()
    });
    let rotates = Memo::new(move |_| {
        app.presence
            .read()
            .as_ref()
            .and_then(|p| p.now.as_ref().map(|n| (n.rotates, n.paused)))
            .unwrap_or_default()
    });
    let (every, unit, order) = (
        RwSignal::new(String::new()),
        RwSignal::new("1".to_string()),
        RwSignal::new(String::new()),
    );
    Effect::new(move |_| {
        let r = rotation.get();
        let minutes = r.interval > 60 && r.interval % 60 == 0;
        unit.set(if minutes { "60" } else { "1" }.into());
        every.set(if minutes { r.interval / 60 } else { r.interval }.to_string());
        order.set(if r.random { "random" } else { "" }.into());
    });
    let limits = move || {
        app.presence
            .read_untracked()
            .as_ref()
            .map_or((10, 86400), |p| (p.min_interval, p.max_interval))
    };
    let timing = move |_| -> Result<Value, Wrong> {
        let unit: i64 = unit.get_untracked().parse().unwrap_or(1);
        let (lo, hi) = limits();
        let n = whole(every, "every", "the time", (lo + unit - 1) / unit, hi / unit)?;
        Ok(Request {
            action: "rotation".into(),
            random: order.get_untracked() == "random",
            interval: n * unit,
            ..Default::default()
        }
        .into())
    };
    let none = Signal::derive(move || !presets.read().iter().any(|p| p.on));
    let row = move |(i, p): (usize, Preset), last: usize| {
        let id = StoredValue::new(p.id.clone());
        let about = move |action: &str, by: i64| -> Result<Value, Wrong> {
            Ok(Request {
                action: action.into(),
                entry: id.get_value(),
                by,
                ..Default::default()
            }
            .into())
        };
        let (preset, name, on) = (p.clone(), p.name.clone(), p.on);
        let edit = move |_| {
            form.preset.set(preset.id.clone());
            form.name.set(preset.name.clone());
            form.fill(&form.status.get_untracked(), &preset.activity);
            window().scroll_to_with_x_and_y(0.0, 0.0);
        };
        view! {
            <li>
                <label class="toggle"><input type="checkbox" role="switch" aria-label=format!("Use {} in the rotation", p.name) prop:checked=on on:change:target=move |e| {
                    let request = Request { action: "enable".into(), entry: id.get_value(), on: e.target().checked(), ..Default::default() };
                    leptos::task::spawn_local(async move { if let Err(e) = call::<Reply>(op::PRESENCE, &request.into()).await { app.failed(e); app.ask_again(); } });
                }/></label>
                <span class="song"><b>{p.name.clone()}</b><span class="muted">{describe(&p.activity)}</span></span>
                <Show when=move || showing.get() == id.get_value()><span class="tag">"Now"</span></Show>
                <span class="tools-row">
                    <Act op=op::PRESENCE class="icon" label=format!("Move {name} up") disabled=Signal::derive(move || i == 0) request=move |_| about("move", -1)><Icon name="up"/></Act>
                    <Act op=op::PRESENCE class="icon" label=format!("Move {name} down") disabled=Signal::derive(move || i == last) request=move |_| about("move", 1)><Icon name="down"/></Act>
                    <button type="button" class="icon" aria-label=format!("Edit {name}") title="Edit" on:click=edit><Icon name="edit"/></button>
                    <Act op=op::PRESENCE class="icon" label=format!("Copy {name}") request=move |_| about("duplicate", 0)><Icon name="copy"/></Act>
                    <Act op=op::PRESENCE class="icon" label=format!("Delete {name}") request=move |_| about("delete", 0) ask=move |_| ("Delete this preset?".into(), format!("“{name}” is removed. This can't be undone."), "Delete")><Icon name="trash"/></Act>
                </span>
            </li>
        }
    };
    view! {
        <Card title="Take turns">
            <p class="muted">"Shows your presets one after the other."</p>
            <Show when=move || !presets.read().is_empty() fallback=|| view! { <Empty icon="badge" title="No presets yet" text="Save at least one above."/> }>
                <ul class="songs">{move || { let all = presets.get(); let last = all.len() - 1; all.into_iter().enumerate().map(|p| row(p, last)).collect_view() }}</ul>
                <div class="fields">
                    <Field label="Order"><select bind:value=order><option value="">"One after the other"</option><option value="random">"Random"</option></select></Field>
                    <Field label="Change every"><input id="every" inputmode="numeric" bind:value=every/></Field>
                    <Field label="Unit"><select bind:value=unit><option value="1">"seconds"</option><option value="60">"minutes"</option></select></Field>
                    <Act op=op::PRESENCE request=timing>"Save"</Act>
                </div>
                <div class="row">
                    {move || { let on = rotation.get().on; view! {
                        <Act op=op::PRESENCE class=if on { "" } else { "main" } disabled=Signal::derive(move || none.get() && !on) request=move |_| Ok(Request { on: !on, ..simple("rotate") }.into())>{if on { "Turn off" } else { "Turn on" }}</Act>
                    } }}
                    {move || { let (rotates, paused) = rotates.get(); rotates.then(|| view! { <Act op=op::PRESENCE request=move |_| Ok(simple(if paused { "resume" } else { "pause" }).into())>{if paused { "Go on" } else { "Pause" }}</Act> }) }}
                    <Act op=op::PRESENCE disabled=Signal::derive(move || none.get() || !app.online()) request=|_| Ok(simple("next").into())>"Next one"</Act>
                </div>
            </Show>
        </Card>
    }
}
