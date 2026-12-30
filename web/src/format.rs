//! Turning numbers and texts into what people read. No browser needed, so all of
//! it has tests.

use std::collections::BTreeMap;

/// 1234567 -> "1,234,567"
pub fn number(n: i64) -> String {
    let digits = n.unsigned_abs().to_string();
    let mut out = String::from(if n < 0 { "-" } else { "" });
    for (i, c) in digits.chars().enumerate() {
        if i > 0 && (digits.len() - i) % 3 == 0 {
            out.push(',');
        }
        out.push(c);
    }
    out
}

/// 75 -> "1:15", 3675 -> "1:01:15"
pub fn clock(seconds: i64) -> String {
    let (h, m, s) = (seconds / 3600, seconds / 60 % 60, seconds % 60);
    if h > 0 {
        format!("{h}:{m:02}:{s:02}")
    } else {
        format!("{m}:{s:02}")
    }
}

/// "1 song", "2 songs"
pub fn count(n: i64, what: &str) -> String {
    format!("{} {what}{}", number(n), if n == 1 { "" } else { "s" })
}

/// XP needed at a level. Only to explain it here: Needed() in
/// internal/storage/rank.go decides.
pub fn needed(level: i64) -> i64 {
    400 + 100 * (level / 4)
}

pub fn is_link(text: &str) -> bool {
    let text = text.trim();
    text.starts_with("https://") || text.starts_with("http://")
}

/// Only web addresses become links; anything else could be a script.
pub fn safe_link(link: &str) -> Option<String> {
    is_link(link).then(|| link.to_string())
}

/// The welcome message as a new member sees it. The server's name comes last, so
/// nothing in it is filled in.
pub fn welcome(text: &str, server: &str, members: i64) -> String {
    text.trim()
        .replace("{user}", "@new member")
        .replace("{members}", &number(members))
        .replace("{server}", server)
}

/// How long Discord counts a text.
pub fn length(text: &str) -> usize {
    text.encode_utf16().count()
}

/// Fills in a presence's variables, like Resolve in internal/presence.
pub fn resolve(text: &str, values: &BTreeMap<String, String>, max: usize) -> String {
    let text = text.split_whitespace().collect::<Vec<_>>().join(" ");
    let mut out = String::new();
    let mut rest = text.as_str();
    while let Some(start) = rest.find('{') {
        out.push_str(&rest[..start]);
        rest = &rest[start..];
        let value = rest.find('}').and_then(|end| {
            let value = values.get(&rest[1..end].to_lowercase())?;
            Some((value, end))
        });
        match value {
            Some((value, end)) => {
                out.push_str(value);
                rest = &rest[end + 1..];
            }
            None => {
                out.push('{');
                rest = &rest[1..];
            }
        }
    }
    out.push_str(rest);
    if length(&out) > max {
        while length(&out) > max.saturating_sub(1) {
            out.pop();
        }
        out.push('…');
    }
    out
}

#[cfg(test)]
mod tests {
    use super::*;

    #[test]
    fn numbers_and_times() {
        assert_eq!(number(0), "0");
        assert_eq!(number(999), "999");
        assert_eq!(number(-1234567), "-1,234,567");
        assert_eq!(clock(5), "0:05");
        assert_eq!(clock(3675), "1:01:15");
        assert_eq!(count(1, "song"), "1 song");
        assert_eq!(count(2000, "song"), "2,000 songs");
        assert_eq!((needed(1), needed(4), needed(20)), (400, 500, 900));
    }

    #[test]
    fn welcome_message() {
        let text = " Hi {user}, {server} has {members}. {nope}\n{user} ";
        let want = "Hi @new member, {user}'s has 1,234. {nope}\n@new member";
        assert_eq!(welcome(text, "{user}'s", 1234), want);
    }

    #[test]
    fn only_web_addresses_are_links() {
        assert!(safe_link("https://youtu.be/x").is_some());
        for bad in ["javascript:alert(1)", "data:text/html,x", "//evil.example", ""] {
            assert_eq!(safe_link(bad), None);
        }
    }

    // the cases of TestResolve in internal/presence
    #[test]
    fn variables() {
        let values = BTreeMap::from(
            [("servers", "3"), ("members", "1,234"), ("ping", "42")].map(|(k, v)| (k.to_string(), v.to_string())),
        );
        for (text, want) in [
            ("Watching over {members} members", "Watching over 1,234 members"),
            ("🥔 PotatoBot | {PING}ms", "🥔 PotatoBot | 42ms"),
            ("{servers}{servers} {nope} {}", "33 {nope} {}"),
            ("{{servers}}", "{3}"),
            ("  a \n b ", "a b"),
            ("{open", "{open"),
        ] {
            assert_eq!(resolve(text, &values, 128), want);
        }
        let long = resolve(&("🥔".repeat(60) + "{members}{members}"), &values, 128);
        assert!(length(&long) <= 128 && long.ends_with('…'), "{long}");
    }
}
