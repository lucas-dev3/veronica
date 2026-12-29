//! Alone in its file: it changes the environment of the whole process.
mod common;
use std::process::Command;

use common::scratch;
use veronica_engine::code;

#[test]
fn a_pasta_de_outro_dono_e_recusada_como_o_git_recusa() {
    let dir = scratch("codigo-dono");
    let work = dir.join("p");
    std::fs::create_dir_all(&work).unwrap();
    assert!(Command::new("git").args(["init", "-q"]).current_dir(&work).status().unwrap().success());
    let repo = code::repo(&work, std::path::Path::new("/x")).unwrap();
    assert!(repo.trusted().is_ok());
    std::env::set_var("GIT_TEST_ASSUME_DIFFERENT_OWNER", "1");
    std::env::set_var("GIT_CONFIG_GLOBAL", dir.join("vazio"));
    std::env::set_var("GIT_CONFIG_NOSYSTEM", "1");
    assert!(repo.trusted().unwrap_err().contains("safe.directory"));
}
