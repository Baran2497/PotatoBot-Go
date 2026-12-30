//! The dashboard. It only shows things and sends requests: every rule is checked
//! by the program that serves it (launcher/) and by the bot.

mod api;
mod format;
mod pages;
mod state;
mod ui;

use leptos::prelude::*;
use pages::{
    guide::Guide, home::Home, login::Login, members::Members, moderation::Moderation, music::Music,
    presence::PresencePage, ranking::Ranking, settings::Settings, welcome::Welcome,
};
use serde_json::Value;
use state::{App, Page, app};
use ui::*;
use wasm_bindgen::JsCast;

fn main() {
    if let Some(boot) = document().get_element_by_id("boot") {
        boot.remove();
    }
    mount_to_body(Dashboard);
}

#[component]
fn Dashboard() -> impl IntoView {
    let app = App::start();
    // only what decides which screen it is, so typing isn't lost when something else changes
    let screen = Memo::new(move |_| match app.hello.read().as_ref() {
        _ if app.closed.get() => "closed",
        None => "loading",
        Some(h) if h.me.is_none() => "login",
        Some(_) => "in",
    });
    view! {
        {move || match screen.get() {
            "closed" => view! { <main class="alone"><Empty icon="power" title="The bot is closed" text="You can close this tab. Open gui.command or gui.bat to start again."/></main> }.into_any(),
            "loading" => view! { <main class="alone"><Loading/><Show when=move || app.offline.get()><p class="muted">"The dashboard can't be reached. Trying again…"</p></Show></main> }.into_any(),
            "login" => view! { <Login/> }.into_any(),
            _ => view! { <Shell/> }.into_any(),
        }}
        <Toasts/>
        <AskFirst/>
    }
}

#[component]
fn Shell() -> impl IntoView {
    let app = app();
    let menu = RwSignal::new(false);
    let brand = move || {
        app.hello
            .read()
            .as_ref()
            .map(|h| (h.emoji.clone(), h.name.clone()))
            .unwrap_or_default()
    };
    let page = Memo::new(move |_| Some(app.page.get()).filter(|p| app.may_see(*p)).unwrap_or(Page::Home));
    let guiding = Memo::new(move |_| app.guiding.get() && app.owner());
    Effect::new(move |_| {
        page.track();
        menu.set(false);
        window().scroll_to_with_x_and_y(0.0, 0.0);
    });
    let item = move |p: Page| {
        let (title, icon, _) = p.about();
        view! {
            <Show when=move || app.may_see(p)>
                <a href=p.link() class="tab" class:extra=extra(p) aria-current=move || (page.get() == p).then_some("page")>
                    <Icon name=icon/><span>{title}</span>
                </a>
            </Show>
        }
    };
    let many = move || app.servers.read().as_ref().is_some_and(|s| s.len() > 1);
    view! {
        <a class="skip-link" href="#content" on:click=move |e| { e.prevent_default(); focus("content"); }>"Skip to the content"</a>
        <div class="shell" class:guiding=guiding>
            <header>
                <a class="brand" href="#home"><span aria-hidden="true">{move || brand().0}</span><b>{move || brand().1}</b></a>
                <Show when=move || app.guild.with(|g| !g.is_empty())>
                    <Show when=many fallback=move || view! { <span class="server">{move || app.guild_name()}</span> }>
                        <select class="server" aria-label="Server" on:change:target=move |e| app.open_server(e.target().value())>
                            <For each=move || app.servers.get().unwrap_or_default() key=|s| (s.id.clone(), s.name.clone()) let(s)>
                                {let id = s.id.clone(); view! { <option value=s.id selected=move || app.guild.get() == id>{s.name}</option> }}
                            </For>
                        </select>
                    </Show>
                </Show>
                <Act op=api::op::LOGOUT class="icon" label="Log out" request=|_| Ok(Value::Null) done=move |_| app.logged_out("")><Icon name="leave"/></Act>
            </header>
            <nav class:open=menu aria-label="Pages">
                {Page::ALL.map(item)}
                <Show when=move || app.owner()>
                    <button type="button" class="tab menu" class:on=move || extra(page.get()) aria-expanded=move || menu.get().to_string() on:click=move |_| menu.update(|m| *m = !*m)>
                        <Icon name="more"/><span>"More"</span>
                    </button>
                </Show>
            </nav>
            <main id="content" tabindex="-1" on:keydown=enter on:input=fixed>
                <Show when=move || app.offline.get()>
                    <p class="notice bad" role="alert"><Icon name="alert"/>"The connection is gone. This page reconnects by itself."</p>
                </Show>
                <Show when=move || app.restart.get() && app.state() != "stopped">
                    <p class="notice" role="status"><Icon name="alert"/><span>"The bot has to restart to use your new settings."</span><Restart/></p>
                </Show>
                {move || if guiding.get() { view! { <Guide/> }.into_any() } else {
                    match page.get() {
                        Page::Home => view! { <Home/> }.into_any(),
                        Page::Music => view! { <Music/> }.into_any(),
                        Page::Members => view! { <Members/> }.into_any(),
                        Page::Moderation => view! { <Moderation/> }.into_any(),
                        Page::Ranking => view! { <Ranking/> }.into_any(),
                        Page::Welcome => view! { <Welcome/> }.into_any(),
                        Page::Presence => view! { <PresencePage/> }.into_any(),
                        Page::Settings => view! { <Settings/> }.into_any(),
                    }
                }}
            </main>
        </div>
    }
}

/// Pages behind "More" on a phone.
fn extra(p: Page) -> bool {
    !matches!(p, Page::Home | Page::Music | Page::Members)
}

/// Enter in a text field presses the button next to it, or the main one of its card.
fn enter(e: leptos::ev::KeyboardEvent) {
    let Some(field) = e.target().and_then(|t| t.dyn_into::<web_sys::HtmlInputElement>().ok()) else {
        return;
    };
    if e.key() != "Enter" || e.is_composing() || matches!(field.type_().as_str(), "checkbox" | "radio" | "color") {
        return;
    }
    let button = |around: &str, which: &str| field.closest(around).ok()??.query_selector(which).ok()?;
    let found = button(".fields, .search", "button")
        .or_else(|| button(".card, .steps > li, dialog", "button.main, button.danger"));
    if let Some(b) = found.and_then(|b| b.dyn_into::<web_sys::HtmlElement>().ok()) {
        e.prevent_default();
        b.click();
    }
}

/// A field that was wrong is being corrected.
fn fixed(e: leptos::ev::Event) {
    if let Some(field) = e.target().and_then(|t| t.dyn_into::<web_sys::Element>().ok()) {
        let _ = field.remove_attribute("aria-invalid");
    }
}

fn focus(id: &str) {
    if let Some(e) = document()
        .get_element_by_id(id)
        .and_then(|e| e.dyn_into::<web_sys::HtmlElement>().ok())
    {
        let _ = e.focus();
    }
}

/// Stops the bot and starts it again.
#[component]
fn Restart() -> impl IntoView {
    let app = app();
    let busy = RwSignal::new(false);
    let restart = move |_| {
        if busy.get_untracked() {
            return;
        }
        busy.set(true);
        leptos::task::spawn_local(async move {
            for op in [api::op::STOP, api::op::START] {
                if let Err(e) = api::call::<api::Reply>(op, &Value::Null).await {
                    app.failed(e);
                }
            }
            app.restart.set(false);
            let _ = busy.try_set(false);
        });
    };
    view! { <button type="button" class="main" class:busy=busy disabled=busy on:click=restart>"Restart now"</button> }
}
