//! The few building blocks all pages are made of.

use leptos::{html, prelude::*, task::spawn_local};
use serde_json::Value;
use wasm_bindgen::JsCast;

use crate::{api::*, state::*};

/// A field to point at, and what's wrong with it.
pub type Wrong = (&'static str, String);

/// Reads a whole number from a text field.
pub fn whole(text: RwSignal<String>, field: &'static str, what: &str, lo: i64, hi: i64) -> Result<i64, Wrong> {
    let text = text.get_untracked();
    match text.trim().parse::<i64>() {
        _ if text.trim().is_empty() => Err((field, format!("Enter {what} first."))),
        Err(_) => Err((field, format!("Use a whole number for {what}."))),
        Ok(n) if n < lo || n > hi => {
            let (lo, hi) = (crate::format::number(lo), crate::format::number(hi));
            Err((field, format!("Use a number between {lo} and {hi} for {what}.")))
        }
        Ok(n) => Ok(n),
    }
}

/// Like `whole`, with decimals.
pub fn decimal(text: RwSignal<String>, field: &'static str, what: &str, hi: f64) -> Result<f64, Wrong> {
    match text.get_untracked().trim().replace(',', ".").parse::<f64>() {
        Ok(n) if (0.0..=hi).contains(&n) => Ok(n),
        _ => Err((field, format!("Use a number between 0 and {hi} for {what}."))),
    }
}

pub fn filled(text: RwSignal<String>, field: &'static str, what: &str) -> Result<String, Wrong> {
    let text = text.get_untracked().trim().to_string();
    if text.is_empty() {
        Err((field, format!("Enter {what} first.")))
    } else {
        Ok(text)
    }
}

fn point_at(field: &str) {
    let found = document()
        .get_element_by_id(field)
        .and_then(|e| e.dyn_into::<web_sys::HtmlElement>().ok());
    if let Some(e) = found {
        let _ = e.set_attribute("aria-invalid", "true");
        let _ = e.focus();
    }
}

/// What a dangerous button asks first: title, text, and the button to go on.
pub type Ask = (String, String, &'static str);

/// A button that does something on the server. It shows that it's working, and
/// then what happened.
#[component]
pub fn Act(
    op: &'static str,
    /// The request, or which field is still wrong.
    #[prop(into)]
    request: Callback<(), Result<Value, Wrong>>,
    #[prop(optional)] class: &'static str,
    #[prop(optional, into)] ask: Option<Callback<(), Ask>>,
    #[prop(optional, into)] done: Option<Callback<Reply>>,
    #[prop(optional, into)] disabled: Signal<bool>,
    /// For buttons with only an icon.
    #[prop(optional, into)]
    label: Option<String>,
    children: Children,
) -> impl IntoView {
    let app = app();
    let busy = RwSignal::new(false);
    let send = Callback::new(move |_: ()| {
        if busy.get_untracked() {
            return;
        }
        let body = match request.run(()) {
            Ok(body) => body,
            Err((field, text)) => {
                app.toast(text, true);
                point_at(field);
                return;
            }
        };
        busy.set(true);
        spawn_local(async move {
            let answer = call::<Reply>(op, &body).await;
            let _ = busy.try_set(false);
            match answer {
                Ok(reply) => {
                    if !reply.text.is_empty() {
                        app.toast(reply.text.clone(), false);
                    }
                    if let Some(done) = done {
                        done.try_run(reply);
                    }
                }
                Err(e) => app.failed(e),
            }
        });
    });
    let click = move |_| match ask {
        // a wrong field comes before the question
        Some(ask) if request.run(()).is_ok() => {
            let (title, text, yes) = ask.run(());
            app.question.set(Some(Question {
                title,
                text,
                yes,
                run: send,
            }));
        }
        _ => send.run(()),
    };
    view! {
        <button type="button" class=class class:busy=busy aria-busy=move || busy.get().to_string()
            disabled=move || disabled.get() aria-label=label.clone() title=label on:click=click>
            {children()}
        </button>
    }
}

#[component]
pub fn Field(
    #[prop(into)] label: String,
    #[prop(optional, into)] hint: Option<String>,
    children: Children,
) -> impl IntoView {
    view! {
        <label class="field">
            <span>{label}</span>
            {hint.map(|h| view! { <small>{h}</small> })}
            {children()}
        </label>
    }
}

/// An on/off switch. `change` is told what was chosen.
#[component]
pub fn Toggle(
    #[prop(into)] on: Signal<bool>,
    #[prop(into)] change: Callback<bool>,
    #[prop(into)] title: String,
    #[prop(optional, into)] text: Option<String>,
) -> impl IntoView {
    view! {
        <label class="toggle">
            <span><b>{title}</b>{text.map(|t| view! { <small>{t}</small> })}</span>
            <input type="checkbox" role="switch" prop:checked=on on:change:target=move |e| change.run(e.target().checked())/>
        </label>
    }
}

#[component]
pub fn Card(
    #[prop(optional, into)] title: Option<String>,
    #[prop(optional)] class: &'static str,
    children: Children,
) -> impl IntoView {
    view! {
        <section class=format!("card {class}")>
            {title.map(|t| view! { <h2>{t}</h2> })}
            {children()}
        </section>
    }
}

/// What's wrong, for the owner to put right.
#[component]
pub fn Problems(list: Vec<String>) -> impl IntoView {
    list.into_iter()
        .map(|w| view! { <p class="notice"><Icon name="alert"/><span>{w}</span></p> })
        .collect_view()
}

pub fn role_name(roles: &[Role], id: &str) -> String {
    let found = roles.iter().find(|r| r.id == id);
    found.map_or("a deleted role".into(), |r| r.name.clone())
}

pub fn channel_options(channels: Vec<Named>) -> impl IntoView {
    channels
        .into_iter()
        .map(|c| {
            let name = format!("{}{}", if c.note.is_empty() { "#" } else { "🔊 " }, c.name);
            view! { <option value=c.id>{name}</option> }
        })
        .collect_view()
}

/// Why some roles can't be chosen.
#[component]
pub fn Refused(roles: Vec<Role>) -> impl IntoView {
    let refused: Vec<_> = roles.into_iter().filter(|r| !r.refused.is_empty()).collect();
    (!refused.is_empty()).then(|| {
        view! {
            <details>
                <summary>"A role is missing?"</summary>
                <ul class="list">{refused.into_iter().map(|r| view! { <li class="muted">{r.refused}</li> }).collect_view()}</ul>
            </details>
        }
    })
}

/// Instead of an empty list or page.
#[component]
pub fn Empty(icon: &'static str, #[prop(into)] title: String, #[prop(optional, into)] text: String) -> impl IntoView {
    view! { <div class="empty"><Icon name=icon/><b>{title}</b><span>{text}</span></div> }
}

#[component]
pub fn Loading() -> impl IntoView {
    view! { <div class="loading" role="status"><span class="hidden">"Loading"</span><i></i><i></i><i></i></div> }
}

/// Shows what was loaded, or that it's loading, or why it couldn't be.
pub fn loaded<T: Clone + 'static, V: IntoView + 'static>(
    data: Option<Result<T, Failed>>,
    show: impl FnOnce(T) -> V,
) -> AnyView {
    match data {
        None => view! { <Loading/> }.into_any(),
        Some(Err(e)) => view! { <Empty icon="alert" title="That didn't work" text=e.text/> }.into_any(),
        Some(Ok(data)) => show(data).into_any(),
    }
}

/// A form made from the server's data. Newer data waits while someone is filling it in.
pub fn form<T, V>(
    data: Memo<Answer<T>>,
    changed: Callback<Reply>,
    show: impl Fn(T, Callback<Reply>) -> V + Send + 'static,
) -> impl IntoView
where
    T: Clone + PartialEq + Send + Sync + 'static,
    V: IntoView + 'static,
{
    let shown = RwSignal::new(data.get_untracked());
    let touched = RwSignal::new(false);
    Effect::new(move |_| {
        let new = data.get();
        if touched.get_untracked() && new.is_some() {
            return;
        }
        touched.set(false);
        if *shown.read_untracked() != new {
            shown.set(new);
        }
    });
    let saved = Callback::new(move |r: Reply| {
        touched.set(false);
        changed.run(r);
    });
    view! { <div class="part" on:input=move |_| touched.set(true)>{move || loaded(shown.get(), |d| show(d, saved))}</div> }
}

/// Keeps a field at the server's value, unless someone changed what's in it.
pub fn follow(field: RwSignal<String>, value: impl Fn() -> String + 'static) {
    Effect::new(move |before: Option<String>| {
        let new = value();
        if before.is_none_or(|b| field.get_untracked() == b) {
            field.set(new.clone());
        }
        new
    });
}

/// A picture from the internet, or an icon if there's none or it doesn't load.
#[component]
pub fn Picture(
    #[prop(into)] src: String,
    #[prop(optional)] class: &'static str,
    #[prop(default = "music")] icon: &'static str,
) -> impl IntoView {
    let broken = RwSignal::new(src.is_empty());
    // YouTube adds black bars above and below
    let bars = src.contains(".ytimg.com/");
    view! {
        <span class=format!("picture {class}") class:bars=bars aria-hidden="true">
            {move || if broken.get() {
                view! { <Icon name=icon/> }.into_any()
            } else {
                view! { <img src=src.clone() alt="" loading="lazy" referrerpolicy="no-referrer" on:error=move |_| broken.set(true)/> }.into_any()
            }}
        </span>
    }
}

#[component]
pub fn Link(#[prop(into)] to: String, children: Children) -> impl IntoView {
    match crate::format::safe_link(&to) {
        Some(to) => view! { <a href=to target="_blank" rel="noopener noreferrer">{children()}</a> }.into_any(),
        None => view! { <span>{children()}</span> }.into_any(),
    }
}

#[component]
pub fn Toasts() -> impl IntoView {
    let app = app();
    view! {
        <div class="toasts" role="status" aria-live="polite">
            <For each=move || app.toasts.get() key=|t| t.id let(t)>
                <div class="toast" class:bad=t.bad>
                    <Icon name=if t.bad { "alert" } else { "check" }/>
                    <span>{t.text}</span>
                    <button type="button" class="icon" aria-label="Close" on:click=move |_| app.toasts.update(|all| all.retain(|o| o.id != t.id))>
                        <Icon name="close"/>
                    </button>
                </div>
            </For>
        </div>
    }
}

/// A window over the page. Escape closes it, and the browser keeps the focus in it.
#[component]
pub fn Window(
    #[prop(into)] open: Signal<bool>,
    #[prop(into)] close: Callback<()>,
    children: Children,
) -> impl IntoView {
    let dialog = NodeRef::<html::Dialog>::new();
    Effect::new(move |_| {
        if let Some(d) = dialog.get() {
            if open.get() {
                if !d.open() {
                    let _ = d.show_modal();
                }
            } else {
                d.close();
            }
        }
    });
    view! { <dialog node_ref=dialog aria-labelledby="window-title" on:close=move |_| close.run(())>{children()}</dialog> }
}

#[component]
pub fn AskFirst() -> impl IntoView {
    let app = app();
    view! {
        <Window open=move || app.question.read().is_some() close=move |_| app.question.set(None)>
            {move || app.question.get().map(|q| view! {
                <h2 id="window-title">{q.title}</h2>
                <p>{q.text}</p>
                <div class="row end">
                    <button type="button" autofocus on:click=move |_| app.question.set(None)>"Cancel"</button>
                    <button type="button" class="danger" on:click=move |_| { app.question.set(None); q.run.run(()); }>{q.yes}</button>
                </div>
            })}
        </Window>
    }
}

/// Simple line drawings, 24 x 24.
#[component]
pub fn Icon(name: &'static str) -> impl IntoView {
    let path = match name {
        "home" => "M4 11l8-7 8 7v9h-5v-6H9v6H4z",
        "music" => "M9 18V6l11-2v12M9 18a3 3 0 1 1-6 0 3 3 0 0 1 6 0zM20 16a3 3 0 1 1-6 0 3 3 0 0 1 6 0z",
        "members" => "M12 8a4 4 0 1 1-8 0 4 4 0 0 1 8 0zM2 20c0-4 3-6 6-6s6 2 6 6M16 5a3 3 0 0 1 0 6M17 14c3 0 5 2 5 6",
        "shield" => "M12 3l8 3v6c0 5-4 8-8 9-4-1-8-4-8-9V6z",
        "trophy" => "M8 4h8v6a4 4 0 0 1-8 0zM8 6H4c0 3 1 5 4 5M16 6h4c0 3-1 5-4 5M12 14v4M8 20h8",
        "welcome" => "M12 20l-8-8a5 5 0 0 1 8-6 5 5 0 0 1 8 6z",
        "badge" => "M4 5h16v11h-9l-5 4v-4H4zM8 9h8M8 12h5",
        "gear" => {
            "M12 15a3 3 0 1 0 0-6 3 3 0 0 0 0 6zM12 2v3M12 19v3M2 12h3M19 12h3M5 5l2 2M17 17l2 2M19 5l-2 2M7 17l-2 2"
        }
        "play" => "M7 4l13 8-13 8z",
        "pause" => "M8 5v14M16 5v14",
        "skip" => "M5 5l10 7-10 7zM19 5v14",
        "shuffle" => "M3 6h4l10 12h4M3 18h4l3-4M14 9l3-3h4M18 3l3 3-3 3M18 15l3 3-3 3",
        "stop" => "M6 6h12v12H6z",
        "leave" => "M10 4H4v16h6M15 8l4 4-4 4M19 12H9",
        "volume" => "M4 9v6h4l5 4V5L8 9zM16 9c2 2 2 4 0 6M19 6c4 4 4 8 0 12",
        "search" => "M17 11a6 6 0 1 1-12 0 6 6 0 0 1 12 0zM16 16l5 5",
        "plus" => "M12 5v14M5 12h14",
        "block" => "M21 12a9 9 0 1 1-18 0 9 9 0 0 1 18 0zM6 6l12 12",
        "trash" => "M4 7h16M9 7V4h6v3M6 7l1 13h10l1-13",
        "up" => "M12 19V5M6 11l6-6 6 6",
        "down" => "M12 5v14M6 13l6 6 6-6",
        "edit" => "M4 20h4L20 8l-4-4L4 16z",
        "copy" => "M8 8h12v12H8zM16 8V4H4v12h4",
        "back" => "M19 12H5M11 6l-6 6 6 6",
        "more" => "M5 12h.01M12 12h.01M19 12h.01",
        "close" => "M6 6l12 12M18 6L6 18",
        "check" => "M5 12l5 5L20 7",
        "alert" => "M12 4l9 16H3zM12 10v4M12 17h.01",
        "power" => "M12 3v9M6 7a8 8 0 1 0 12 0",
        _ => "",
    };
    view! { <svg viewBox="0 0 24 24" class="ico" class:solid=matches!(name, "play" | "stop") aria-hidden="true"><path d=path></path></svg> }
}
