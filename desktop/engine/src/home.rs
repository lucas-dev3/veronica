//! Where veronica keeps everything.
use std::path::PathBuf;

/// The folder of the data, by the environment `get` reads.
pub fn from(get: impl Fn(&str) -> Option<String>, windows: bool) -> Result<PathBuf, String> {
    let set = |k: &str| get(k).filter(|v| !v.is_empty());
    if let Some(home) = set("VERONICA_HOME") {
        return Ok(home.into());
    }
    if let Some(config) = set("XDG_CONFIG_HOME") {
        return Ok(PathBuf::from(config).join("veronica"));
    }
    match set(if windows { "USERPROFILE" } else { "HOME" }) {
        Some(user) => Ok(PathBuf::from(user).join(".config").join("veronica")),
        None => Err("não sei onde fica a sua pasta de usuário; defina VERONICA_HOME".into()),
    }
}

pub fn default_home() -> Result<PathBuf, String> {
    from(|k| std::env::var(k).ok(), cfg!(windows))
}
