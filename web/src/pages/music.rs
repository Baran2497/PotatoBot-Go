use gloo_timers::future::TimeoutFuture;
use leptos::{prelude::*, task::spawn_local};
use serde_json::Value;

use crate::{api::*, format::*, state::*, ui::*};

fn details(t: &Song) -> String {
    let time = t.duration.map(clock).unwrap_or_default();
    [t.artist.clone(), time, t.requested_by.clone()]
        .into_iter()
        .filter(|s| !s.is_empty())
        .collect::<Vec<_>>()
        .join(" · ")
}

/// The song that's playing, with how far it is.
#[component]
pub fn Playing(#[prop(optional)] large: bool) -> impl IntoView {
    let app = app();
    let current = Memo::new(move |_| app.music.read().as_ref().map(|m| m.current.clone()));
    move || {
        match current.get() {
        None => view! { <Loading/> }.into_any(),
        Some(None) => view! { <Empty icon="music" title="Nothing is playing" text=if large { "Search for a song to start." } else { "" }/> }.into_any(),
        Some(Some(t)) => {
            let end = t.duration;
            let by = [t.artist.clone(), format!("requested by {}", t.requested_by)].into_iter().filter(|s| !s.is_empty()).collect::<Vec<_>>().join(" · ");
            let part = move || end.filter(|e| *e > 0).map_or(100.0, |e| app.position() as f64 / e as f64 * 100.0);
            view! {
                <div class="playing" class:large=large>
                    <Picture src=t.cover.clone() class="cover"/>
                    <div class="song">
                        <b class="title"><Link to=t.url.clone()>{t.title.clone()}</Link></b>
                        <span class="muted">{by}</span>
                        <div class="bar" role="progressbar" aria-label="Position in the song" aria-valuemin="0" aria-valuemax="100" aria-valuenow=move || (part() as i64).to_string()>
                            <i style:width=move || format!("{:.1}%", part())></i>
                        </div>
                        <span class="times"><span>{move || clock(app.position())}</span><span>{end.map_or("live".into(), clock)}</span></span>
                    </div>
                </div>
            }.into_any()
        }
    }
    }
}

fn request(app: App, action: &str, amount: i64) -> Request {
    Request {
        guild: app.guild.get_untracked(),
        action: action.into(),
        amount,
        ..Default::default()
    }
}

fn player(app: App, action: &str, amount: i64) -> Value {
    request(app, action, amount).into()
}

#[component]
pub fn Music() -> impl IntoView {
    let app = app();
    app.show_log.set(false);
    view! {
        <h1>"Music"</h1>
        <Show when=move || app.online() fallback=|| view! { <Empty icon="power" title="The bot is offline" text="Music works again when it's back."/> }>
            <Show when=move || app.servers.read().as_ref().is_none_or(|s| !s.is_empty()) fallback=|| view! { <Empty icon="members" title="No server yet" text="The bot and you have to be in the same server."/> }>
                <div class="columns">
                    <Card class="player"><Playing large=true/><Controls/></Card>
                    <div class="stack"><Add/><Queue/></div>
                </div>
                <Show when=move || app.owner()><Blacklist/></Show>
            </Show>
        </Show>
    }
}

#[component]
fn Controls() -> impl IntoView {
    let app = app();
    let nothing = Signal::derive(move || app.music.read().as_ref().is_none_or(|m| m.current.is_none()));
    let paused = move || app.music.read().as_ref().is_some_and(|m| m.paused);
    let away = Signal::derive(move || app.music.read().as_ref().is_none_or(|m| m.channel.is_empty()));
    let toggle = move |_| {
        let was = paused();
        let request = request(app, if was { "resume" } else { "pause" }, 0);
        spawn_local(app.player_now(request, move |m| m.paused = !was));
    };
    // one at a time, or a double click skips two songs
    let skipping = RwSignal::new(false);
    let skip = move |_| {
        if skipping.get_untracked() {
            return;
        }
        skipping.set(true);
        spawn_local(async move {
            let next = |m: &mut Player| {
                m.current = (!m.queue.is_empty()).then(|| m.queue.remove(0));
                m.paused &= m.current.is_some();
                m.position = 0;
            };
            app.player_now(request(app, "skip", 0), next).await;
            let _ = skipping.try_set(false);
        });
    };
    let volume = RwSignal::new(100);
    let moving = RwSignal::new(0);
    Effect::new(move |_| {
        if let Some(v) = app.music.read().as_ref().map(|m| m.volume)
            && moving.get_untracked() == 0
        {
            volume.set(v);
        }
    });
    let set_volume = move |v: i64| {
        volume.set(v);
        moving.update(|m| *m += 1);
        spawn_local(async move {
            TimeoutFuture::new(200).await;
            // only the newest position is sent
            if volume.try_get_untracked() == Some(v)
                && let Err(e) = call::<Reply>(op::PLAYER, &player(app, "volume", v)).await
            {
                if volume.try_get_untracked() == Some(v)
                    && let Some(m) = app.music.read_untracked().as_ref()
                {
                    volume.set(m.volume);
                }
                app.failed(e);
                app.undo();
            }
            moving.try_update(|m| *m -= 1);
        });
    };
    let button = move |action: &'static str, label: &'static str| {
        view! {
            <Act op=op::PLAYER class="icon" label=label disabled=nothing request=move |_| Ok(player(app, action, 0))><Icon name=action/></Act>
        }
    };
    view! {
        <div class="controls">
            {button("shuffle", "Shuffle the queue")}
            <button type="button" class="play main" disabled=nothing aria-label=move || if paused() { "Play" } else { "Pause" } on:click=toggle>
                {move || view! { <Icon name=if paused() || nothing.get() { "play" } else { "pause" }/> }}
            </button>
            <button type="button" class="icon" disabled=nothing aria-label="Skip this song" title="Skip this song" on:click=skip><Icon name="skip"/></button>
            <Act op=op::PLAYER class="icon" label="Stop and clear the queue" disabled=nothing request=move |_| Ok(player(app, "stop", 0))
                ask=move |_| ("Stop the music?".into(), "The song stops and the queue is cleared, for everyone who's listening.".into(), "Stop")><Icon name="stop"/></Act>
        </div>
        <label class="volume" title="At 100% the original sound is passed on untouched, which is the best quality.">
            <Icon name="volume"/><span class="hidden">"Volume"</span>
            <input type="range" min="0" max="200" step="5" prop:value=move || volume.get().to_string() on:input:target=move |e| set_volume(e.target().value().parse().unwrap_or(100))/>
            <output>{move || format!("{}%", volume.get())}</output>
        </label>
        <Show when=move || volume.get() == 100><p class="muted center">"Original quality"</p></Show>
        <Show when=move || !away.get()>
            <div class="row between">
                <span class="muted">"In " {move || app.music.read().as_ref().map(|m| m.channel.clone())}</span>
                <Act op=op::PLAYER request=move |_| Ok(player(app, "leave", 0)) ask=move |_| ("Leave the voice channel?".into(), "The music stops and the queue is cleared.".into(), "Leave")><Icon name="leave"/>"Leave"</Act>
            </div>
        </Show>
    }
}

#[component]
fn Add() -> impl IntoView {
    let app = app();
    let text = RwSignal::new(String::new());
    let channel = RwSignal::new(String::new());
    let found = RwSignal::new(None::<Result<Vec<Song>, Failed>>);
    let searching = RwSignal::new(false);
    let typed = StoredValue::new(0);
    // a moment after the last letter
    let search = move || {
        typed.update_value(|n| *n += 1);
        let mine = typed.get_value();
        let q = text.get_untracked().trim().to_string();
        if q.chars().count() < 2 || is_link(&q) {
            searching.set(false);
            found.set(None);
            return;
        }
        searching.set(true);
        spawn_local(async move {
            TimeoutFuture::new(450).await;
            if typed.try_get_value() != Some(mine) {
                return;
            }
            let request = Request {
                guild: app.guild.get_untracked(),
                text: q,
                ..Default::default()
            };
            let answer = call::<Vec<Song>>(op::SEARCH, &request.into()).await;
            if typed.try_get_value() == Some(mine) {
                searching.set(false);
                found.set(Some(answer));
            }
        });
    };
    let play = move |song: String| -> Result<Value, Wrong> {
        if song.trim().is_empty() {
            return Err(("song", "Enter a song or a link first.".into()));
        }
        Ok(Request {
            guild: app.guild.get_untracked(),
            text: song,
            channel: channel.get_untracked(),
            ..Default::default()
        }
        .into())
    };
    let clear = Callback::new(move |_: Reply| {
        let _ = text.try_set(String::new());
        let _ = found.try_set(None);
    });
    let place = move || {
        let music = app.music.read();
        let m = music.as_ref();
        if m.is_some_and(|m| m.yours) {
            "Your voice channel"
        } else if m.is_some_and(|m| !m.channel.is_empty()) {
            "Where the bot is now"
        } else {
            "Choose a voice channel…"
        }
    };
    let channels = Memo::new(move |_| {
        app.music
            .read()
            .as_ref()
            .map(|m| m.channels.clone())
            .unwrap_or_default()
    });
    view! {
        <Card title="Add a song">
            <form class="search" role="search" on:submit=move |e| e.prevent_default()>
                <Icon name="search"/>
                <input id="song" type="search" autocomplete="off" maxlength="500" placeholder="Search, or paste a link" aria-label="Search for a song, or paste a link"
                    bind:value=text on:input=move |_| search()/>
                <Act op=op::PLAY class="main" request=move |_| play(text.get_untracked()) done=clear>"Play"</Act>
            </form>
            <label class="where"><span class="muted">"Play in"</span>
                <select bind:value=channel>
                    <option value="">{place}</option>
                    <For each=move || channels.get() key=|c| (c.id.clone(), c.name.clone(), c.listeners) let(c)>
                        <option value=c.id>{if c.listeners > 0 { format!("{} ({} in it)", c.name, c.listeners) } else { c.name }}</option>
                    </For>
                </select>
            </label>
            <div aria-live="polite" aria-busy=move || searching.get().to_string()>
                {move || if searching.get() && found.read().is_none() {
                    view! { <Loading/> }.into_any()
                } else {
                    found.get().map(|f| loaded(Some(f), move |list: Vec<Song>| if list.is_empty() {
                        view! { <Empty icon="search" title="Nothing found" text="Try other words, or paste a link."/> }.into_any()
                    } else {
                        view! { <ul class="songs" class:old=searching>{list.into_iter().map(|t| {
                            let url = t.url.clone();
                            view! {
                                <li>
                                    <Picture src=t.cover.clone()/>
                                    <span class="song"><b>{t.title.clone()}</b><span class="muted">{details(&t)}</span></span>
                                    {if t.blocked {
                                        view! { <span class="tag">"Blacklisted"</span> }.into_any()
                                    } else {
                                        view! { <Act op=op::PLAY class="icon" label=format!("Play {}", t.title) request=move |_| play(url.clone())><Icon name="plus"/></Act> }.into_any()
                                    }}
                                </li>
                            }
                        }).collect_view()}</ul> }.into_any()
                    })).into_any()
                }}
            </div>
        </Card>
    }
}

#[component]
fn Queue() -> impl IntoView {
    let app = app();
    let queue = Memo::new(move |_| app.music.read().as_ref().map(|m| m.queue.clone()).unwrap_or_default());
    let current = Memo::new(move |_| app.music.read().as_ref().and_then(|m| m.current.clone()));
    let choose = RwSignal::new(None::<Song>);
    let title = move || {
        let q = queue.read();
        let time = q.iter().filter_map(|t| t.duration).sum::<i64>();
        if q.is_empty() {
            "Up next".into()
        } else {
            format!("Up next: {}, {}", count(q.len() as i64, "song"), clock(time))
        }
    };
    view! {
        <section class="card">
            <h2>{title}</h2>
            <Show when=move || !queue.read().is_empty() fallback=|| view! { <Empty icon="music" title="The queue is empty" text="Songs you add wait here."/> }>
                <ol class="songs">
                    {move || queue.get().into_iter().enumerate().map(|(i, t)| {
                        let (song, name, remove, about) = (t.clone(), t.title.clone(), format!("Remove {}", t.title), details(&t));
                        view! {
                            <li>
                                <span class="muted">{i + 1}</span>
                                <Picture src=t.cover.clone()/>
                                <span class="song"><b><Link to=t.url.clone()>{t.title.clone()}</Link></b><span class="muted">{about}</span></span>
                                <Show when=move || app.owner()>
                                    {let (song, name) = (song.clone(), name.clone()); view! {
                                        <button type="button" class="icon" aria-label=format!("Blacklist {name}") title="Blacklist" on:click=move |_| choose.set(Some(song.clone()))><Icon name="block"/></button>
                                    }}
                                </Show>
                                <Act op=op::PLAYER class="icon" label=remove request=move |_| Ok(player(app, "remove", i as i64 + 1))><Icon name="close"/></Act>
                            </li>
                        }
                    }).collect_view()}
                </ol>
            </Show>
            <Show when=move || app.owner() && current.read().is_some()>
                <button type="button" class="quiet" on:click=move |_| choose.set(current.get_untracked())><Icon name="block"/>"Blacklist the song that's playing"</button>
            </Show>
        </section>
        <BlockSong song=choose/>
    }
}

/// Asks how much to block of a song that's in the queue.
#[component]
fn BlockSong(song: RwSignal<Option<Song>>) -> impl IntoView {
    let app = app();
    let all = RwSignal::new(false);
    let reason = RwSignal::new(String::new());
    let request = move |_| {
        let t = song.get_untracked().unwrap_or_default();
        let every = all.get_untracked();
        let kind = match (every, t.by.is_empty()) {
            (false, _) => "link",
            (true, true) => "title",
            (true, false) => "title_artist",
        };
        Ok(Request {
            guild: app.guild.get_untracked(),
            action: "add".into(),
            r#match: kind.into(),
            link: t.url,
            match_url: t.match_url,
            title: if every { t.song } else { t.title },
            artist: if every { t.by } else { t.artist },
            reason: reason.get_untracked(),
            ..Default::default()
        }
        .into())
    };
    view! {
        <Window open=move || song.read().is_some() close=move |_| { song.set(None); all.set(false); reason.set(String::new()); }>
            {move || song.get().map(|t| {
                let every = if t.by.is_empty() { format!("Every upload of “{}”, by anyone", t.song) } else { format!("Every upload of “{}” by {}", t.song, t.by) };
                view! {
                    <h2 id="window-title">"Blacklist this song?"</h2>
                    <p>{format!("“{}” can't be played in {} anymore, and leaves the queue now.", t.title, app.guild_name())}</p>
                    <label class="check"><input type="radio" name="how" prop:checked=move || !all.get() on:change=move |_| all.set(false)/>"Only this exact track"</label>
                    <label class="check"><input type="radio" name="how" prop:checked=all on:change=move |_| all.set(true)/>{every}</label>
                    <Field label="Reason (optional)"><input maxlength="300" autocomplete="off" bind:value=reason/></Field>
                    <div class="row end">
                        <button type="button" on:click=move |_| song.set(None)>"Cancel"</button>
                        <Act op=op::BLACKLIST class="danger" request=request done=move |_| song.set(None)>"Blacklist"</Act>
                    </div>
                }
            })}
        </Window>
    }
}

/// How a song can be blocked: its name in the API, title, label, example, explanation.
const WAYS: [(&str, &str, &str, &str, &str); 4] = [
    (
        "link",
        "Exact track",
        "Link or YouTube video ID",
        "https://…",
        "Blocks this one track from YouTube, Spotify or SoundCloud.",
    ),
    (
        "title_artist",
        "Title and artist",
        "Song title",
        "For example Hello",
        "Blocks every upload of this song by this artist, on every site.",
    ),
    (
        "title",
        "Exact title",
        "Song title",
        "For example Hello",
        "Blocks every song with exactly this title. “Hello” doesn't block “Hello World”.",
    ),
    (
        "keyword",
        "Keyword",
        "Keyword or phrase",
        "For example nightcore",
        "Blocks every title and artist with these words. That can be a lot, so be specific.",
    ),
];

#[component]
fn Blacklist() -> impl IntoView {
    let app = app();
    let open = RwSignal::new(false);
    view! {
        <details class="card" on:toggle=move |_| open.update(|o| *o = !*o)>
            <summary>"Song blacklist"</summary>
            <Show when=move || open.get() && !app.guild.read().is_empty()><BlacklistBody/></Show>
        </details>
    }
}

#[component]
fn BlacklistBody() -> impl IntoView {
    let app = app();
    let way = RwSignal::new("link".to_string());
    let about = move || WAYS.into_iter().find(|w| w.0 == way.get()).unwrap_or(WAYS[0]);
    let (text, artist, reason, filter) = (
        RwSignal::new(String::new()),
        RwSignal::new(String::new()),
        RwSignal::new(String::new()),
        RwSignal::new(String::new()),
    );
    let queue = Memo::new(move |_| app.music.read().as_ref().map(|m| m.queue.len()));
    let list = LocalResource::new(move || {
        queue.track(); // blacklisting a queued song shortens the queue
        let request = Request {
            guild: app.guild.get(),
            action: "list".into(),
            ..Default::default()
        };
        async move { call::<Vec<Blocked>>(op::BLACKLIST, &request.into()).await }
    });
    let add = move |_| {
        let kind = way.get_untracked();
        let words = filled(text, "block-text", "what to block")?;
        let by = if kind == "title_artist" {
            filled(artist, "block-artist", "the artist")?
        } else {
            String::new()
        };
        let (link, title) = if kind == "link" {
            (words, String::new())
        } else {
            (String::new(), words)
        };
        Ok(Request {
            guild: app.guild.get_untracked(),
            action: "add".into(),
            r#match: kind,
            link,
            title,
            artist: by,
            reason: reason.get_untracked(),
            ..Default::default()
        }
        .into())
    };
    let show = move |all: Vec<Blocked>| {
        let words: Vec<String> = filter
            .get()
            .to_lowercase()
            .split_whitespace()
            .map(String::from)
            .collect();
        let total = all.len();
        let kind = |k: &str| WAYS.iter().find(|w| w.0 == k).map_or("", |w| w.1);
        let found: Vec<Blocked> = all
            .into_iter()
            .filter(|e| {
                let all = [&e.title, &e.artist, &e.platform, &e.url, &e.reason, kind(&e.r#match)]
                    .join(" ")
                    .to_lowercase();
                words.iter().all(|w| all.contains(w))
            })
            .collect();
        if found.is_empty() {
            let title = if total == 0 {
                "No songs are blocked in this server"
            } else {
                "Nothing matches your search"
            };
            return view! { <Empty icon="block" title=title/> }.into_any();
        }
        let more = found.len().saturating_sub(200);
        view! {
            <ul class="songs tall">{found.into_iter().take(200).map(|e| {
                let (id, name) = (e.id.clone(), e.title.clone());
                let remove = format!("Remove {name} from the blacklist");
                let day = js_sys::Date::new(&e.added.clone().into()).to_locale_date_string("default", &js_sys::Object::new());
                view! {
                    <li>
                        <span class="song">
                            <b><Link to=e.url.clone()>{e.title.clone()}</Link>{(!e.artist.is_empty()).then(|| format!(" by {}", e.artist))}</b>
                            <span class="muted">{[kind(&e.r#match).to_string(), e.platform.clone(), String::from(day)].into_iter().filter(|s| !s.is_empty() && s != "Any").collect::<Vec<_>>().join(" · ")}</span>
                            {(!e.reason.is_empty()).then(|| view! { <span class="muted">"Reason: "{e.reason.clone()}</span> })}
                        </span>
                        <Act op=op::BLACKLIST class="icon" label=remove done=move |_| list.refetch()
                            ask=move |_| ("Remove from the blacklist?".into(), format!("“{name}” can be played in {} again.", app.guild_name()), "Remove")
                            request=move |_| Ok(Request { guild: app.guild.get_untracked(), action: "remove".into(), entry: id.clone(), ..Default::default() }.into())>
                            <Icon name="trash"/>
                        </Act>
                    </li>
                }
            }).collect_view()}</ul>
            {(more > 0).then(|| view! { <p class="muted">{format!("And {} more. Search to find them.", number(more as i64))}</p> })}
        }.into_any()
    };
    view! {
        <div class="fields">
            <Field label="Block by"><select bind:value=way>{WAYS.map(|w| view! { <option value=w.0>{w.1}</option> })}</select></Field>
            <label class="field grow"><span>{move || about().2}</span><input id="block-text" maxlength="1000" autocomplete="off" placeholder=move || about().3 bind:value=text/></label>
            <Show when=move || way.get() == "title_artist"><Field label="Artist"><input id="block-artist" maxlength="200" autocomplete="off" bind:value=artist/></Field></Show>
            <Field label="Reason (optional)"><input maxlength="300" autocomplete="off" bind:value=reason/></Field>
            <Act op=op::BLACKLIST class="main" request=add done=move |_| { for s in [text, artist, reason] { let _ = s.try_set(String::new()); } list.refetch(); }>"Block"</Act>
        </div>
        <p class="muted">{move || about().4}</p>
        <input type="search" autocomplete="off" placeholder="Search the blacklist" aria-label="Search the blacklist" bind:value=filter/>
        {move || loaded(list.get(), show)}
    }
}
