//! What the models were asked to read and write, and how much of the limit of
//! an account is gone. Kept apart from the conversations: clearing one does
//! not undo what was spent.

use std::collections::{BTreeMap, HashMap};
use std::path::Path;

use chrono::{DateTime, Datelike, Days, Local, NaiveDate, TimeZone};
use serde_json::{json, Value};

use crate::{accounts, agents, db};

const DAYS: u64 = 14;
const WEEKS: u64 = 8;
const WINDOWS: [(&str, &str); 2] = [("five_hour", "five"), ("seven_day", "week")];

/// What one model spent in one turn.
pub struct Spent {
    pub model: String,
    pub input: u64,
    pub output: u64,
    /// Read from the cache: kept apart from the input, which it would hide.
    pub cache: u64,
    /// In dollars, as the provider priced it; nothing when it did not say.
    pub cost: Option<f64>,
}

fn by_model(models: &Value) -> Option<Vec<Spent>> {
    let spent = models.as_object()?.iter().map(|(model, m)| {
        let n = |k: &str| m[k].as_u64().unwrap_or(0);
        Spent {
            model: model.clone(),
            input: n("inputTokens") + n("cacheCreationInputTokens"),
            output: n("outputTokens"),
            cache: n("cacheReadInputTokens"),
            cost: m["costUSD"].as_f64().filter(|c| c.is_finite() && *c >= 0.0),
        }
    });
    Some(spent.collect())
}

fn unpriced(usage: &Value, model: &str, [input, written, output, cache]: [&str; 4]) -> Vec<Spent> {
    let n = |k: &str| usage[k].as_u64().unwrap_or(0);
    vec![Spent { model: model.into(), input: n(input) + n(written), output: n(output), cache: n(cache), cost: None }]
}

/// What a turn of a claude that stays open says it spent. Its `modelUsage`
/// and `total_cost_usd` run over the whole process, so only what is told of
/// this turn is priced.
pub fn claude(result: &Value) -> Vec<Spent> {
    by_model(&result["model_usage_since_last_result"]).unwrap_or_else(|| {
        unpriced(&result["usage"], "", ["input_tokens", "cache_creation_input_tokens", "output_tokens", "cache_read_input_tokens"])
    })
}

/// The same, of a claude that answered once and left: all it counts is this.
pub fn once(result: &Value) -> Vec<Spent> {
    by_model(&result["model_usage_since_last_result"]).or_else(|| by_model(&result["modelUsage"])).unwrap_or_else(|| claude(result))
}

/// The same, of a provider over ACP, which tells no price.
pub fn acp(usage: &Value, model: &str) -> Vec<Spent> {
    unpriced(usage, model, ["inputTokens", "cachedWriteTokens", "outputTokens", "cachedReadTokens"])
}

/// A turn is never lost because its count could not be written.
pub fn spend(home: &Path, agent: &str, account: &str, spent: Vec<Spent>) {
    let Ok(db) = db::open(home) else { return };
    let at = Local::now().timestamp();
    for s in spent.iter().filter(|s| s.input > 0 || s.output > 0 || s.cache > 0 || s.cost.is_some_and(|c| c > 0.0)) {
        let _ = db.execute(
            "insert into spend (at, agent, account, input, output, model, cache, cost) values (?1, ?2, ?3, ?4, ?5, ?6, ?7, ?8)",
            rusqlite::params![at, agent, account, s.input as i64, s.output as i64, s.model, s.cache as i64, s.cost],
        );
    }
}

/// The windows a rate_limit_event tells; one it does not tell stays as it was.
pub fn save_limits(home: &Path, account: &str, event: &Value) {
    let Ok(db) = db::open(home) else { return };
    for (name, _) in WINDOWS {
        let w = &event["rate_limit_info"]["unifiedWindows"][name];
        let used = w["utilization"].as_f64().filter(|u| (0.0..=100.0).contains(u));
        let resets = w["resetsAt"].as_i64().filter(|t| *t > 0);
        if let (Some(used), Some(resets)) = (used, resets) {
            let _ = db.execute(
                "insert or replace into limits (account, window, used, resets, seen) values (?1, ?2, ?3, ?4, ?5)",
                rusqlite::params![account, name, used, resets, Local::now().timestamp()],
            );
        }
    }
}

/// What the provider was asked and said: a slot with no window is emptied.
pub fn keep_limits(home: &Path, account: &str, windows: [Option<(f64, i64)>; 2]) {
    let Ok(db) = db::open(home) else { return };
    for ((name, _), window) in WINDOWS.iter().zip(windows) {
        let _ = match window {
            Some((used, resets)) => db.execute(
                "insert or replace into limits (account, window, used, resets, seen) values (?1, ?2, ?3, ?4, ?5)",
                rusqlite::params![account, name, used, resets, Local::now().timestamp()],
            ),
            None => db.execute("delete from limits where account = ?1 and window = ?2", [account, name]),
        };
    }
}

fn monday(day: NaiveDate) -> NaiveDate {
    day - Days::new(day.weekday().num_days_from_monday().into())
}

/// What a day, an agent or a model adds up to.
#[derive(Default)]
struct Sum {
    input: i64,
    output: i64,
    cache: i64,
    /// The sum of what was priced; nothing when none of it was.
    cost: Option<f64>,
    /// Some of it has no price.
    partial: bool,
    /// The priced part, by model.
    models: BTreeMap<String, f64>,
}

impl Sum {
    fn add(&mut self, model: &str, input: i64, output: i64, cache: i64, cost: Option<f64>) {
        self.input += input;
        self.output += output;
        self.cache += cache;
        match cost {
            Some(c) => {
                self.cost = Some(self.cost.unwrap_or(0.0) + c);
                *self.models.entry(model.into()).or_default() += c;
            }
            None => self.partial = true,
        }
    }

    fn shown(&self) -> Value {
        json!({"input": self.input, "output": self.output, "cache": self.cache, "cost": self.cost, "partial": self.partial})
    }

    /// The dearest first, then the biggest.
    fn after(&self, other: &Sum) -> std::cmp::Ordering {
        let cost = |s: &Sum| s.cost.unwrap_or(0.0);
        cost(other).total_cmp(&cost(self)).then_with(|| (other.input + other.output).cmp(&(self.input + self.output)))
    }
}

fn ranked(sums: HashMap<String, Sum>, key: &str) -> Vec<Value> {
    let mut sums: Vec<(String, Sum)> = sums.into_iter().collect();
    sums.sort_by(|a, b| a.1.after(&b.1).then_with(|| a.0.cmp(&b.0)));
    sums.into_iter()
        .map(|(name, sum)| {
            let mut shown = sum.shown();
            shown[key] = name.into();
            shown
        })
        .collect()
}

fn buckets(totals: &HashMap<NaiveDate, Sum>, last: NaiveDate, count: u64, step: u64) -> Vec<Value> {
    let none = Sum::default();
    (0..count)
        .rev()
        .map(|back| {
            let day = last - Days::new(back * step);
            let sum = totals.get(&day).unwrap_or(&none);
            let mut shown = sum.shown();
            shown["date"] = day.to_string().into();
            shown["models"] = json!(sum.models);
            shown
        })
        .collect()
}

/// What the account has left, as far as it is known: the windows the provider
/// told, or the week against the ceiling the user declared.
fn limit_of(db: &rusqlite::Connection, account: &accounts::Account, now: DateTime<Local>) -> Result<Value, String> {
    let said = |e: rusqlite::Error| e.to_string();
    let mut shown = json!({"account": account.id, "label": account.label, "kind": account.kind, "five": null, "week": null, "cap": null});
    for (name, key) in WINDOWS {
        let window = db.query_row("select used, resets, seen from limits where account = ?1 and window = ?2", [account.id.as_str(), name], |r| {
            Ok(json!({"used": r.get::<_, f64>(0)?, "resets": r.get::<_, i64>(1)?, "seen": r.get::<_, i64>(2)?}))
        });
        if let Ok(window) = window {
            shown[key] = window;
        }
    }
    if account.limit > 0 && account.kind != "claude-code" {
        let first = monday(now.date_naive());
        // Midnight of the zone; a day whose midnight does not exist starts at UTC's.
        let start = |day: NaiveDate| {
            let midnight = day.and_time(Default::default());
            midnight.and_local_timezone(Local).earliest().map_or_else(|| midnight.and_utc().timestamp(), |t| t.timestamp())
        };
        let used: i64 = db
            .query_row("select coalesce(sum(input + output), 0) from spend where account = ?1 and at >= ?2", rusqlite::params![account.id, start(first)], |r| r.get(0))
            .map_err(said)?;
        shown["cap"] = json!({"limit": account.limit, "used": used, "resets": start(first + Days::new(7))});
    }
    Ok(shown)
}

/// usage.limit: the account the agent answers with.
pub fn limit(home: &Path, agent: &str, now: DateTime<Local>) -> Result<Value, String> {
    let all = accounts::load(home);
    let loaded = agents::load(home, &all);
    let found = loaded.agents.iter().find(|a| a.path == agent).ok_or_else(|| format!("agente desconhecido: {agent}"))?;
    match accounts::of_agent(&all, &found.backend, &found.provider) {
        Some(account) => limit_of(&db::open(home)?, account, now),
        None => Ok(Value::Null),
    }
}

/// What the usage screen shows.
pub fn view(home: &Path, now: DateTime<Local>) -> Result<Value, String> {
    let db = db::open(home)?;
    let said = |e: rusqlite::Error| e.to_string();
    let today = now.date_naive();
    let week_ago = today - Days::new(6);
    let since = monday(today) - Days::new(7 * (WEEKS - 1));
    let (mut days, mut weeks) = (HashMap::<NaiveDate, Sum>::new(), HashMap::<NaiveDate, Sum>::new());
    let (mut agents, mut models) = (HashMap::<String, Sum>::new(), HashMap::<String, Sum>::new());
    let mut found = db.prepare("select at, agent, model, input, output, cache, cost from spend where at >= ?1").map_err(said)?;
    // A day ahead of the first one: the zone is applied row by row.
    let from = (since - Days::new(1)).and_time(Default::default()).and_utc().timestamp();
    let mut rows = found.query([from]).map_err(said)?;
    while let Some(r) = rows.next().map_err(said)? {
        let at: i64 = r.get(0).map_err(said)?;
        let (agent, model): (String, String) = (r.get(1).map_err(said)?, r.get(2).map_err(said)?);
        let (input, output, cache) = (r.get(3).map_err(said)?, r.get(4).map_err(said)?, r.get(5).map_err(said)?);
        let cost: Option<f64> = r.get(6).map_err(said)?;
        let Some(day) = Local.timestamp_opt(at, 0).single().map(|t| t.date_naive()) else { continue };
        let add = |sum: &mut Sum| sum.add(&model, input, output, cache, cost);
        add(days.entry(day).or_default());
        add(weeks.entry(monday(day)).or_default());
        if day >= week_ago {
            add(agents.entry(agent).or_default());
            add(models.entry(model.clone()).or_default());
        }
    }

    let mut limits = Vec::new();
    for account in accounts::load(home) {
        let shown = limit_of(&db, &account, now)?;
        // Claude is listed even before its first reading.
        if account.kind == "claude-code" || account.limit > 0 || !shown["five"].is_null() || !shown["week"].is_null() {
            limits.push(shown);
        }
    }

    Ok(json!({
        "limits": limits,
        "days": buckets(&days, today, DAYS, 1),
        "weeks": buckets(&weeks, monday(today), WEEKS, 7),
        "agents": ranked(agents, "path"),
        "models": ranked(models, "model"),
    }))
}
