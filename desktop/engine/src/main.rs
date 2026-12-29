//! The engine as a program of its own, for where the window does not run: it
//! reads requests and writes messages, one JSON a line.
use std::io::{BufRead, Write};

use veronica_engine::{home, Engine};

fn main() {
    veronica_engine::ear::serve_if_asked();
    let home = match home::default_home() {
        Ok(home) => home,
        Err(why) => {
            eprintln!("{why}");
            std::process::exit(1);
        }
    };
    let out = std::io::stdout();
    let engine = Engine::start(home, env!("CARGO_PKG_VERSION").into(), move |line| {
        let mut out = out.lock();
        // A window that is gone reads nothing: the end of the input follows.
        let _ = writeln!(out, "{line}").and_then(|()| out.flush());
    });
    for line in std::io::stdin().lock().lines() {
        let Ok(line) = line else { break };
        engine.send(line);
    }
    engine.close();
}
