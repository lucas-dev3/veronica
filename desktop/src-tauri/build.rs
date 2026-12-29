use std::path::PathBuf;
use std::{env, fs};

fn main() {
    // The engine of Linux goes inside the app, to run in a distribution of the
    // WSL. Built without it (npm run motor-linux), the app says it is missing.
    let built = "../engine/target/release/veronica-engine";
    println!("cargo::rerun-if-changed={built}");
    let into = PathBuf::from(env::var_os("OUT_DIR").expect("set by cargo")).join("motor-linux");
    println!("cargo::rerun-if-env-changed=VERONICA_RELEASE");
    if fs::copy(built, &into).is_err() {
        // A release for Windows without it would not run in the WSL.
        let windows = env::var("CARGO_CFG_TARGET_OS").is_ok_and(|os| os == "windows");
        assert!(!windows || env::var_os("VERONICA_RELEASE").is_none(), "falta o motor Linux em {built}");
        fs::write(&into, "").expect("OUT_DIR is writable");
    }
    tauri_build::build()
}
