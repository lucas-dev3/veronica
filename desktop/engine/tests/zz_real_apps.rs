//! The real login of the apps, one service each, with whoever is at the
//! browser. Ignored by default:
//! cargo test --test zz_real_apps -- --ignored --nocapture --exact linear
use std::fs;
use std::path::PathBuf;
use std::sync::atomic::AtomicBool;

use veronica_engine::apps;

/// The data of this run; the token goes away with it.
struct Scratch(PathBuf);

impl Drop for Scratch {
    fn drop(&mut self) {
        let _ = fs::remove_dir_all(&self.0);
    }
}

fn real(id: &str) {
    let home = Scratch(std::env::temp_dir().join(format!("veronica-real-apps-{}-{id}", std::process::id())));
    apps::connect(&home.0, id, &AtomicBool::new(false), |url| {
        println!("\nAbra este endereço no navegador e autorize (há 10 minutos):\n\n{url}\n");
    })
    .unwrap();
    println!("{id}: conectado. Buscando as ferramentas...");
    let tools = apps::server_tools(&home.0, id).unwrap();
    let read_only = tools.iter().filter(|t| t.read_only).count();
    println!("{id}: {} ferramentas, {read_only} com readOnlyHint: true\n", tools.len());
    for tool in &tools {
        println!("  readOnlyHint={:<5}  {}", tool.read_only, tool.name);
    }
    assert!(!tools.is_empty());
}

#[test]
#[ignore = "login real no navegador"]
fn atlassian() {
    real("atlassian");
}

#[test]
#[ignore = "login real no navegador"]
fn notion() {
    real("notion");
}

#[test]
#[ignore = "login real no navegador"]
fn linear() {
    real("linear");
}
