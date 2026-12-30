use leptos::prelude::*;

use crate::{state::*, ui::*};

#[component]
pub fn Login() -> impl IntoView {
    let app = app();
    let hello = app.hello.get_untracked().unwrap_or_default();
    view! {
        <main class="alone">
            <div class="card login">
                <span class="big" aria-hidden="true">{hello.emoji}</span>
                <h1>{hello.name}</h1>
                {move || Some(app.login_note.get()).filter(|n| !n.is_empty()).map(|n| view! { <p class="notice bad" role="alert"><Icon name="alert"/>{n}</p> })}
                <p>"Type " <code>"/panel"</code> " in a server with this bot. Only you see the answer: a link that logs you in here."</p>
                <Show when=move || hello.discord_login>
                    <a class="button main" href="/login/discord" rel="external">"Log in with Discord"</a>
                </Show>
                <p class="muted">"Is the bot on this computer? Then open " <code>"gui.command"</code> " or " <code>"gui.bat"</code> " again."</p>
            </div>
        </main>
    }
}
