//! Asks the program of an account how much of its limit is gone. No message
//! goes to a model: it is a question to the program, which already has the
//! login.

use std::io::{BufRead, BufReader, Write};
use std::path::Path;
use std::process::{Command, Stdio};
use std::sync::mpsc::{self, RecvTimeoutError};
use std::thread;
use std::time::{Duration, Instant};

use chrono::DateTime;
use serde_json::{json, Value};

use crate::accounts::Account;
use crate::process::{hide, kill_tree, Control};
use crate::providers::Tools;
use crate::{db, usage};

const PATIENCE: Duration = Duration::from_secs(30);
/// Each question starts a program.
const APART: i64 = 60;

/// The slots of the answer: what is in them, or None for one with no window.
type Windows = [Option<(f64, i64)>; 2];

/// Reads the limits of the account and keeps them. One that cannot be read
/// leaves what was there: the meter is never a reason to fail.
pub fn refresh(home: &Path, tools: &Tools, account: &Account, control: &Control) {
    let ask = match account.kind.as_str() {
        "claude-code" => claude,
        "codex" => codex,
        _ => return,
    };
    // A download that was not checked yet is never run.
    if !tools.installed(&account.kind) || !take_turn(home, &account.id).unwrap_or(false) {
        return;
    }
    if let Some(windows) = ask(tools, account, control) {
        usage::keep_limits(home, &account.id, windows);
    }
}

/// Whether the account is due to be asked, noting that it was.
fn take_turn(home: &Path, account: &str) -> Result<bool, String> {
    let mut db = db::open(home)?;
    let key = format!("usage_asked {account}");
    let now = chrono::Utc::now().timestamp();
    db::transaction(&mut db, |tx| {
        let last = db::value(tx, &key)?.and_then(|v| v.parse::<i64>().ok());
        if last.is_some_and(|last| now - last < APART) {
            return Ok(false);
        }
        db::put(tx, &key, &now.to_string())?;
        Ok(true)
    })
}

fn claude(tools: &Tools, account: &Account, control: &Control) -> Option<Windows> {
    let command = tools.of(account, &["-p", "--input-format", "stream-json", "--output-format", "stream-json", "--verbose", "--setting-sources", "", "--strict-mcp-config"])?;
    let ask = [
        json!({"type": "control_request", "request_id": "i", "request": {"subtype": "initialize"}}),
        json!({"type": "control_request", "request_id": "u", "request": {"subtype": "get_usage", "skipBehaviors": true}}),
    ];
    let answer = exchange(command, &ask, PATIENCE / tools.pace, control, |m| m["type"] == "control_response" && m["response"]["request_id"] == "u")?;
    let usage = &answer["response"]["response"];
    match usage["rate_limits_available"].as_bool()? {
        false => Some([None, None]),
        true => {
            let limits = usage["rate_limits"].as_object()?;
            // An answer that names neither window is not about them.
            if !limits.contains_key("five_hour") && !limits.contains_key("seven_day") {
                return None;
            }
            Some(["five_hour", "seven_day"].map(|name| {
                let w = limits.get(name)?;
                let resets = DateTime::parse_from_rfc3339(w["resets_at"].as_str()?).ok()?.timestamp();
                Some((w["utilization"].as_f64()? / 100.0, resets))
            }))
        }
    }
}

fn codex(tools: &Tools, account: &Account, control: &Control) -> Option<Windows> {
    let command = tools.of(account, &["app-server"])?;
    let ask = [
        json!({"method": "initialize", "id": 0, "params": {"clientInfo": {"name": "veronica", "title": "Veronica", "version": env!("CARGO_PKG_VERSION")}}}),
        json!({"method": "initialized", "params": {}}),
        json!({"method": "account/rateLimits/read", "id": 1}),
    ];
    let answer = exchange(command, &ask, PATIENCE / tools.pace, control, |m| m["id"] == 1 && m["method"].is_null())?;
    let limits = answer["result"]["rateLimits"].as_object()?;
    if !limits.contains_key("primary") && !limits.contains_key("secondary") {
        return None;
    }
    Some([300, 10080].map(|minutes| {
        let w = limits.values().find(|w| w["windowDurationMins"] == minutes)?;
        Some((w["usedPercent"].as_f64()? / 100.0, w["resetsAt"].as_i64()?))
    }))
}

/// Writes the lines and waits for the one wanted, then ends the program. Its
/// input stays open meanwhile: one that sees it closed may leave unanswered.
fn exchange(mut command: Command, lines: &[Value], patience: Duration, control: &Control, wanted: impl Fn(&Value) -> bool) -> Option<Value> {
    hide(&mut command);
    command.current_dir(std::env::temp_dir()).stdin(Stdio::piped()).stdout(Stdio::piped()).stderr(Stdio::null());
    let mut child = command.spawn().ok()?;
    #[cfg(windows)]
    let _tie = crate::process::tie::Tie::new(&child);
    let mut input = child.stdin.take();
    let sent: String = lines.iter().map(|l| format!("{l}\n")).collect();
    let written = input.as_mut().map(|i| i.write_all(sent.as_bytes()));
    let (say, heard) = mpsc::channel();
    let output = child.stdout.take();
    thread::spawn(move || {
        for line in output.into_iter().flat_map(|o| BufReader::new(o).lines()) {
            let Ok(line) = line else { break };
            if say.send(line).is_err() {
                break;
            }
        }
    });
    let start = Instant::now();
    let mut found = None;
    while matches!(written, Some(Ok(()))) && found.is_none() && !control.stopped() && start.elapsed() < patience {
        match heard.recv_timeout(Duration::from_millis(50)) {
            Ok(line) => found = serde_json::from_str::<Value>(&line).ok().filter(|m| wanted(m)),
            Err(RecvTimeoutError::Timeout) => {}
            Err(RecvTimeoutError::Disconnected) => break,
        }
    }
    kill_tree(&mut child);
    found
}
