// The new versions of the app: looked for in the releases on GitHub and
// installed only when the user says so. What is downloaded is checked against
// the key in tauri.conf.json.

use serde::Serialize;
use tauri::{AppHandle, Manager};
use tauri_plugin_updater::{Update, UpdaterExt};

/// Set by the workflow that publishes. A build of one's own would be replaced
/// by a release with less in it, so it does not look.
const RELEASE: bool = option_env!("VERONICA_RELEASE").is_some();

#[derive(Serialize)]
pub struct Available {
    version: String,
    notes: String,
}

async fn newer(app: &AppHandle) -> Result<Option<Update>, String> {
    if !RELEASE {
        return Err("esta é uma compilação local: não há atualização automática".into());
    }
    let asked = match app.updater() {
        Ok(updater) => updater.check().await,
        Err(why) => Err(why),
    };
    asked.map_err(|e| format!("não deu para procurar versão nova: {e}"))
}

#[tauri::command]
pub async fn update_check(app: AppHandle) -> Result<Option<Available>, String> {
    Ok(newer(&app).await?.map(|u| Available { version: u.version, notes: u.body.unwrap_or_default() }))
}

/// Installs the version the user was shown and opens the app again. The agents
/// at work stop: the page says so before asking.
#[tauri::command]
pub async fn update_install(app: AppHandle, version: String) -> Result<(), String> {
    let update = newer(&app).await?.filter(|u| u.version == version).ok_or("essa versão não é mais a última; procure de novo")?;
    let package = update.download(|_, _| {}, || {}).await.map_err(|e| format!("não deu para baixar a versão nova: {e}"))?;
    // Only now: a download that fails leaves the agents working.
    let engine = app.state::<crate::Running>().engine.lock().unwrap().take();
    if let Some(engine) = engine {
        engine.close();
    }
    update.install(package).map_err(|e| format!("não deu para instalar a versão nova: {e}"))?;
    app.restart()
}
