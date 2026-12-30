//! What the page can ask the server. `internal/api/api.go` explains every name,
//! and the test below compares the two.

use std::collections::BTreeMap;

use serde::{Deserialize, Deserializer, Serialize, de::DeserializeOwned};
use serde_json::{Value, json};

macro_rules! ops {
    ($($name:ident = $text:literal),* $(,)?) => {
        /// Every op, as POST /api/<op>.
        pub mod op {
            #![allow(dead_code)] // some only go from the launcher to the bot
            $(pub const $name: &str = $text;)*
            #[cfg(test)]
            pub const ALL: &[&str] = &[$($text),*];
        }
    };
}

ops! {
    BANS = "bans",
    BLACKLIST = "blacklist",
    FILTER = "filter",
    HELLO = "hello",
    INSTALL = "install",
    LIVE = "live",
    LOCKDOWN = "lockdown",
    LOGIN = "login",
    LOGOUT = "logout",
    LOGOUT_ALL = "logout_all",
    MEMBER = "member",
    MEMBERS = "members",
    MOD = "mod",
    MUSIC = "music",
    PLAY = "play",
    PLAYER = "player",
    PRESENCE = "presence",
    QUIT = "quit",
    RANK = "rank",
    REWARD = "reward",
    ROLEMENU = "rolemenu",
    SAVE = "save",
    SEARCH = "search",
    SERVER = "server",
    SERVERRANK = "serverrank",
    SERVERS = "servers",
    SETUP = "setup",
    STAFF = "staff",
    START = "start",
    STOP = "stop",
    WARNINGS = "warnings",
    WELCOME = "welcome",
}

#[derive(Clone, Debug, Default, PartialEq, Serialize, Deserialize)]
#[cfg_attr(test, serde(deny_unknown_fields))]
pub struct Request {
    pub code: String,
    pub guild: String,
    pub user: String,
    pub channel: String,
    pub action: String,
    pub text: String,
    pub reason: String,
    pub amount: i64,
    pub level: i64,
    pub xp: i64,
    pub multiplier: f64,
    pub on: bool,
    pub keep_xp: bool,
    #[serde(deserialize_with = "or_empty")]
    pub roles: Vec<String>,
    pub entry: String,
    pub r#match: String,
    pub link: String,
    pub match_url: String,
    pub title: String,
    pub artist: String,
    pub status: String,
    pub kind: String,
    pub name: String,
    pub by: i64,
    pub random: bool,
    pub interval: i64,
}

#[derive(Clone, Debug, Default, PartialEq, Serialize, Deserialize)]
#[cfg_attr(test, serde(deny_unknown_fields))]
pub struct Reply {
    pub text: String,
    pub after: Option<Rank>,
}

#[derive(Clone, Debug, Default, PartialEq, Serialize, Deserialize)]
#[cfg_attr(test, serde(deny_unknown_fields))]
pub struct Hello {
    pub name: String,
    pub emoji: String,
    pub link: String,
    pub discord_login: bool,
    pub me: Option<Me>,
}

#[derive(Clone, Debug, Default, PartialEq, Serialize, Deserialize)]
#[cfg_attr(test, serde(deny_unknown_fields))]
pub struct Me {
    pub name: String,
    pub guild: String,
    pub owner: bool,
    pub local: bool,
}

#[derive(Clone, Debug, Default, PartialEq, Serialize, Deserialize)]
#[cfg_attr(test, serde(deny_unknown_fields))]
pub struct Watch {
    pub guild: String,
    pub music: bool,
    pub presence: bool,
    pub log: Option<i64>,
    pub seen: Seen,
}

#[derive(Clone, Debug, Default, PartialEq, Serialize, Deserialize)]
#[cfg_attr(test, serde(deny_unknown_fields))]
pub struct Seen {
    pub status: String,
    pub music: String,
    pub presence: String,
}

#[derive(Clone, Debug, Default, PartialEq, Serialize, Deserialize)]
#[cfg_attr(test, serde(deny_unknown_fields))]
pub struct Live {
    pub status: Option<Status>,
    pub music: Option<Player>,
    pub presence: Option<Presence>,
    pub log: Option<Vec<String>>,
    pub log_next: i64,
    pub seen: Seen,
}

#[derive(Clone, Debug, Default, PartialEq, Serialize, Deserialize)]
#[cfg_attr(test, serde(deny_unknown_fields))]
pub struct Status {
    pub state: String,
    pub note: String,
    pub address: String,
    #[serde(deserialize_with = "or_empty")]
    pub features: BTreeMap<String, bool>,
}

#[derive(Clone, Debug, Default, PartialEq, Serialize, Deserialize)]
#[cfg_attr(test, serde(deny_unknown_fields))]
pub struct Player {
    pub channel: String,
    pub yours: bool,
    #[serde(deserialize_with = "or_empty")]
    pub channels: Vec<Voice>,
    pub current: Option<Song>,
    #[serde(deserialize_with = "or_empty")]
    pub queue: Vec<Song>,
    pub volume: i64,
    pub paused: bool,
    pub position: i64,
}

#[derive(Clone, Debug, Default, PartialEq, Serialize, Deserialize)]
#[cfg_attr(test, serde(deny_unknown_fields))]
pub struct Voice {
    pub id: String,
    pub name: String,
    pub listeners: i64,
}

#[derive(Clone, Debug, Default, PartialEq, Serialize, Deserialize)]
#[cfg_attr(test, serde(deny_unknown_fields))]
pub struct Song {
    pub title: String,
    pub artist: String,
    pub song: String,
    pub by: String,
    pub url: String,
    pub match_url: String,
    pub cover: String,
    pub platform: String,
    pub duration: Option<i64>,
    pub requested_by: String,
    pub blocked: bool,
}

#[derive(Clone, Debug, Default, PartialEq, Serialize, Deserialize)]
#[cfg_attr(test, serde(deny_unknown_fields))]
pub struct Named {
    pub id: String,
    pub name: String,
    pub note: String,
    pub icon: String,
}

#[derive(Clone, Debug, Default, PartialEq, Serialize, Deserialize)]
#[cfg_attr(test, serde(deny_unknown_fields))]
pub struct Server {
    #[serde(deserialize_with = "or_empty")]
    pub channels: Vec<Named>,
    pub lockdown: bool,
    pub multiplier: f64,
    #[serde(deserialize_with = "or_empty")]
    pub block: Vec<String>,
    #[serde(deserialize_with = "or_empty")]
    pub allow: Vec<String>,
    #[serde(deserialize_with = "or_empty")]
    pub roles: Vec<Role>,
    pub log: String,
    #[serde(deserialize_with = "or_empty")]
    pub warnings: Vec<String>,
    pub members: i64,
    #[serde(deserialize_with = "or_empty")]
    pub rewards: Vec<Reward>,
    pub greeting: Option<Greeting>,
    pub new_role: String,
    #[serde(deserialize_with = "or_empty")]
    pub welcome_problems: Vec<String>,
    pub role_menu: Option<RoleMenu>,
    #[serde(deserialize_with = "or_empty")]
    pub menu_problems: Vec<String>,
}

#[derive(Clone, Debug, Default, PartialEq, Serialize, Deserialize)]
#[cfg_attr(test, serde(deny_unknown_fields))]
pub struct Reward {
    pub role: String,
    pub level: i64,
    pub problem: String,
}

#[derive(Clone, Debug, Default, PartialEq, Serialize, Deserialize)]
#[cfg_attr(test, serde(deny_unknown_fields))]
pub struct Greeting {
    pub on: bool,
    pub channel: String,
    pub text: String,
}

#[derive(Clone, Debug, Default, PartialEq, Serialize, Deserialize)]
#[cfg_attr(test, serde(deny_unknown_fields))]
pub struct RoleMenu {
    pub channel: String,
    pub text: String,
    #[serde(deserialize_with = "or_empty")]
    pub roles: Vec<String>,
}

#[derive(Clone, Debug, Default, PartialEq, Serialize, Deserialize)]
#[cfg_attr(test, serde(deny_unknown_fields))]
pub struct Role {
    pub id: String,
    pub name: String,
    pub mods: bool,
    pub refused: String,
}

#[derive(Clone, Debug, Default, PartialEq, Serialize, Deserialize)]
#[cfg_attr(test, serde(deny_unknown_fields))]
pub struct Members {
    pub total: i64,
    #[serde(deserialize_with = "or_empty")]
    pub members: Vec<Person>,
}

#[derive(Clone, Debug, Default, PartialEq, Serialize, Deserialize)]
#[cfg_attr(test, serde(deny_unknown_fields))]
pub struct Person {
    pub id: String,
    pub name: String,
    pub tag: String,
    pub avatar: String,
    pub bot: bool,
    pub owner: bool,
    pub rank: Rank,
    pub warnings: i64,
    pub timeout: Option<String>,
}

#[derive(Clone, Debug, Default, PartialEq, Serialize, Deserialize)]
#[cfg_attr(test, serde(deny_unknown_fields))]
pub struct Rank {
    pub level: i64,
    pub xp: i64,
    pub needed: i64,
    pub multiplier: f64,
    pub position: i64,
}

#[derive(Clone, Debug, Default, PartialEq, Serialize, Deserialize)]
#[cfg_attr(test, serde(deny_unknown_fields))]
pub struct Blocked {
    pub id: String,
    pub r#match: String,
    pub title: String,
    pub artist: String,
    pub platform: String,
    pub url: String,
    pub reason: String,
    pub added: String,
}

#[derive(Clone, Debug, Default, PartialEq, Serialize, Deserialize)]
#[cfg_attr(test, serde(deny_unknown_fields))]
pub struct Presence {
    pub status: String,
    pub activity: Activity,
    #[serde(deserialize_with = "or_empty")]
    pub presets: Vec<Preset>,
    pub rotation: Rotation,
    #[serde(deserialize_with = "or_empty")]
    pub variables: Vec<Variable>,
    pub max_text: i64,
    pub min_interval: i64,
    pub max_interval: i64,
    pub now: Option<PresenceNow>,
    pub bot: Option<Named>,
}

#[derive(Clone, Debug, Default, PartialEq, Serialize, Deserialize)]
#[cfg_attr(test, serde(deny_unknown_fields))]
pub struct Activity {
    pub kind: String,
    pub text: String,
    pub link: String,
}

#[derive(Clone, Debug, Default, PartialEq, Serialize, Deserialize)]
#[cfg_attr(test, serde(deny_unknown_fields))]
pub struct Preset {
    pub id: String,
    pub name: String,
    pub on: bool,
    pub activity: Activity,
}

#[derive(Clone, Debug, Default, PartialEq, Serialize, Deserialize)]
#[cfg_attr(test, serde(deny_unknown_fields))]
pub struct Rotation {
    pub on: bool,
    pub random: bool,
    pub interval: i64,
}

#[derive(Clone, Debug, Default, PartialEq, Serialize, Deserialize)]
#[cfg_attr(test, serde(deny_unknown_fields))]
pub struct Variable {
    pub name: String,
    pub what: String,
}

#[derive(Clone, Debug, Default, PartialEq, Serialize, Deserialize)]
#[cfg_attr(test, serde(deny_unknown_fields))]
pub struct PresenceNow {
    pub active: Option<Activity>,
    pub status: String,
    pub preset: String,
    pub name: String,
    pub rotates: bool,
    pub paused: bool,
    pub next_in: i64,
    pub waiting: bool,
    pub error: String,
    #[serde(deserialize_with = "or_empty")]
    pub values: BTreeMap<String, String>,
}

#[derive(Clone, Debug, Default, PartialEq, Serialize, Deserialize)]
#[cfg_attr(test, serde(deny_unknown_fields))]
pub struct Setup {
    pub error: String,
    pub token_set: bool,
    pub app_id: String,
    pub owner_id: String,
    pub punishment: String,
    pub max_warnings: i64,
    pub timeout_minutes: i64,
    pub tunnel: bool,
    pub color: String,
    pub name: String,
    pub emoji: String,
    pub link: String,
    pub fact: String,
    #[serde(deserialize_with = "or_empty")]
    pub features: Vec<Switch>,
    #[serde(deserialize_with = "or_empty")]
    pub tools: Vec<Tool>,
    pub can_install: bool,
}

#[derive(Clone, Debug, Default, PartialEq, Serialize, Deserialize)]
#[cfg_attr(test, serde(deny_unknown_fields))]
pub struct Switch {
    pub id: String,
    pub title: String,
    pub what: String,
    pub on: bool,
}

#[derive(Clone, Debug, Default, PartialEq, Serialize, Deserialize)]
#[cfg_attr(test, serde(deny_unknown_fields))]
pub struct Tool {
    pub name: String,
    pub what: String,
    pub ok: bool,
    pub optional: bool,
}

#[derive(Clone, Debug, Default, PartialEq, Serialize, Deserialize)]
#[cfg_attr(test, serde(deny_unknown_fields))]
pub struct Change {
    pub token: Option<String>,
    pub owner_id: Option<String>,
    pub punishment: Option<String>,
    pub max_warnings: Option<i64>,
    pub timeout_minutes: Option<i64>,
    pub tunnel: Option<bool>,
    pub color: Option<String>,
    pub name: Option<String>,
    pub emoji: Option<String>,
    pub link: Option<String>,
    pub fact: Option<String>,
    pub features: Option<BTreeMap<String, bool>>,
}

/// Go writes an empty list as null.
fn or_empty<'de, D: Deserializer<'de>, T: Default + Deserialize<'de>>(d: D) -> Result<T, D::Error> {
    Ok(Option::deserialize(d)?.unwrap_or_default())
}

impl From<Request> for Value {
    fn from(r: Request) -> Value {
        serde_json::to_value(r).unwrap_or_default()
    }
}

impl From<Change> for Value {
    fn from(c: Change) -> Value {
        serde_json::to_value(c).unwrap_or_default()
    }
}

/// Why a call didn't work. `code` is 0 when the server couldn't be reached.
#[derive(Clone, Debug, PartialEq)]
pub struct Failed {
    pub code: u16,
    pub text: String,
}

pub async fn call<T: DeserializeOwned>(op: &str, body: &Value) -> Result<T, Failed> {
    call_until(op, body, None).await
}

/// Like `call`, but `stop` can end it early.
pub async fn call_until<T: DeserializeOwned>(
    op: &str,
    body: &Value,
    stop: Option<&web_sys::AbortSignal>,
) -> Result<T, Failed> {
    let lost = |_| Failed {
        code: 0,
        text: "The dashboard can't be reached. Check that the bot's window is still open.".into(),
    };
    let request = gloo_net::http::Request::post(&format!("/api/{op}"))
        .abort_signal(stop)
        .json(body)
        .map_err(lost)?;
    let answer = request.send().await.map_err(lost)?;
    let code = answer.status();
    let value: Value = answer.json().await.map_err(lost)?;
    if code != 200 {
        let text = value["error"].as_str().unwrap_or("Something went wrong.");
        return Err(Failed {
            code,
            text: text.into(),
        });
    }
    let value = if value.is_null() { json!([]) } else { value };
    serde_json::from_value(value).map_err(|e| Failed {
        code,
        text: format!("The answer wasn't understood ({e}). Reload the page."),
    })
}

#[cfg(test)]
mod tests {
    use super::*;

    fn same<T: Serialize + DeserializeOwned>(samples: &Value, name: &str) {
        let sample = &samples[name];
        let read: T = serde_json::from_value(sample.clone()).unwrap_or_else(|e| panic!("{name}: {e}"));
        assert_eq!(&serde_json::to_value(read).unwrap(), sample, "{name}");
        let empty = without_lists(sample.clone());
        serde_json::from_value::<T>(empty).unwrap_or_else(|e| panic!("{name} with empty lists: {e}"));
    }

    fn without_lists(v: Value) -> Value {
        match v {
            Value::Array(_) => Value::Null,
            Value::Object(all) => all.into_iter().map(|(k, v)| (k, without_lists(v))).collect(),
            v => v,
        }
    }

    #[test]
    fn names_are_the_same_as_in_go() {
        let samples: Value = serde_json::from_str(include_str!("samples.json")).unwrap();
        same::<Request>(&samples, "Request");
        same::<Change>(&samples, "Change");
        same::<Watch>(&samples, "Watch");
        same::<Live>(&samples, "Live");
        same::<Reply>(&samples, "Reply");
        same::<Hello>(&samples, "Hello");
        same::<Server>(&samples, "Server");
        same::<Members>(&samples, "Members");
        same::<Blocked>(&samples, "Blocked");
        same::<Setup>(&samples, "Setup");
        same::<Named>(&samples, "Named");
        same::<Song>(&samples, "Song");
        assert_eq!(serde_json::to_value(op::ALL).unwrap(), samples["ops"]);
    }
}
