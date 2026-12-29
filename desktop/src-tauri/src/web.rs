// The pages of the links, in tabs: each a view of its own laid over the main
// window, where the app's page says. They have none of the app's permissions
// (capabilities/) and none of its commands (main.rs). Linux has no tabs: see
// Cargo.toml.

/// Where in the window a view goes, in the units of the app's page.
#[derive(serde::Deserialize)]
#[cfg_attr(target_os = "linux", allow(dead_code))]
pub struct Area {
    x: f64,
    y: f64,
    width: f64,
    height: f64,
}

/// The address to tell for a view that says it is at `now`, having loaded
/// `loaded`. Only a move inside the same site counts: while another loads,
/// `now` may already be its address with the old page still on screen.
#[cfg_attr(target_os = "linux", allow(dead_code))]
fn address(loaded: &tauri::Url, now: tauri::Url) -> tauri::Url {
    if now.origin() == loaded.origin() { now } else { loaded.clone() }
}

#[tauri::command]
pub fn web_tabs() -> bool {
    cfg!(not(target_os = "linux"))
}

#[cfg(not(target_os = "linux"))]
pub use views::*;

#[cfg(not(target_os = "linux"))]
mod views {
    use super::{address, Area};
    use std::collections::BTreeMap;
    use std::sync::Mutex;
    use tauri::webview::{NewWindowResponse, PermissionKind, PermissionResponse, WebviewBuilder};
    use tauri::{AppHandle, Emitter, LogicalPosition, LogicalSize, Manager, Url, Webview, WebviewUrl};

    #[derive(Clone, serde::Serialize)]
    #[serde(tag = "kind", rename_all = "camelCase")]
    enum Told {
        Page { id: u32, url: String, title: Option<String> },
        New { id: u32, url: String },
    }

    /// What each view last loaded.
    static LOADED: Mutex<BTreeMap<u32, Url>> = Mutex::new(BTreeMap::new());

    fn current(view: &Webview, id: u32) -> Option<String> {
        let loaded = LOADED.lock().unwrap().get(&id).cloned()?;
        Some(address(&loaded, view.url().ok()?).to_string())
    }

    fn label(id: u32) -> String {
        format!("web-{id}")
    }

    fn tell(webview: &Webview, id: u32, title: Option<String>) {
        if let Some(url) = current(webview, id) {
            let _ = webview.emit_to("main", "web", Told::Page { id, url, title });
        }
    }

    /// Puts the tab's view in its place, creating it at `url` the first time.
    // Async: making a view from a plain command hangs on Windows.
    #[tauri::command(async)]
    pub fn web_show(app: AppHandle, id: u32, url: String, area: Area) -> Result<(), String> {
        let position = LogicalPosition::new(area.x, area.y);
        let size = LogicalSize::new(area.width, area.height);
        let failed = |e: tauri::Error| e.to_string();
        if let Some(view) = app.get_webview(&label(id)) {
            view.set_position(position).map_err(failed)?;
            view.set_size(size).map_err(failed)?;
            return view.show().map_err(failed);
        }
        let url = Url::parse(&url).ok().filter(crate::outside).ok_or("link não permitido")?;
        let opener = app.clone();
        let view = WebviewBuilder::new(label(id), WebviewUrl::External(url))
            .on_navigation(crate::outside)
            .on_new_window(move |url, _| {
                if crate::outside(&url) {
                    let _ = opener.emit_to("main", "web", Told::New { id, url: url.to_string() });
                }
                NewWindowResponse::Deny
            })
            // A page of someone else's gets no device nor what was copied.
            .on_permission_request(|_, kind| match kind {
                PermissionKind::Microphone | PermissionKind::Camera | PermissionKind::Geolocation | PermissionKind::ClipboardRead => PermissionResponse::Deny,
                _ => PermissionResponse::Default,
            })
            .on_page_load(move |view, page| {
                LOADED.lock().unwrap().insert(id, page.url().clone());
                tell(&view, id, None);
            })
            // Also the address of a site that changes it without loading again.
            .on_document_title_changed(move |view, title| tell(&view, id, Some(title)));
        let window = app.get_window("main").ok_or("a janela não está aberta")?;
        window.add_child(view, position, size).map(|_| ()).map_err(failed)
    }

    #[tauri::command]
    pub fn web_hide(app: AppHandle, id: u32) -> Result<(), String> {
        app.get_webview(&label(id)).map_or(Ok(()), |view| view.hide().map_err(|e| e.to_string()))
    }

    #[tauri::command]
    pub fn web_close(app: AppHandle, id: u32) -> Result<(), String> {
        app.get_webview(&label(id)).map_or(Ok(()), |view| view.close().map_err(|e| e.to_string()))
    }

    /// Takes the tab to an address typed in its bar.
    #[tauri::command]
    pub fn web_load(app: AppHandle, id: u32, url: String) -> Result<(), String> {
        let url = Url::parse(&url).ok().filter(crate::outside).ok_or("link não permitido")?;
        app.get_webview(&label(id)).map_or(Ok(()), |view| view.navigate(url).map_err(|e| e.to_string()))
    }

    #[tauri::command]
    pub fn web_address(app: AppHandle, id: u32) -> Option<String> {
        current(&app.get_webview(&label(id))?, id)
    }

    #[tauri::command]
    pub fn web_go(app: AppHandle, id: u32, step: String) -> Result<(), String> {
        let Some(view) = app.get_webview(&label(id)) else { return Ok(()) };
        match step.as_str() {
            "back" => view.eval("history.back()"),
            "forward" => view.eval("history.forward()"),
            _ => view.reload(),
        }
        .map_err(|e| e.to_string())
    }

    #[tauri::command]
    pub fn web_reset(app: AppHandle) {
        for (name, view) in app.webviews() {
            if name.starts_with("web-") {
                let _ = view.close();
            }
        }
    }
}

// Never called: web_tabs says there are no tabs.
#[cfg(target_os = "linux")]
pub use none::*;

#[cfg(target_os = "linux")]
mod none {
    use super::Area;

    #[tauri::command]
    pub fn web_show(id: u32, url: String, area: Area) -> Result<(), String> {
        let _ = (id, url, area);
        Err("sem abas no Linux".into())
    }

    #[tauri::command]
    pub fn web_hide(id: u32) {
        let _ = id;
    }

    #[tauri::command]
    pub fn web_close(id: u32) {
        let _ = id;
    }

    #[tauri::command]
    pub fn web_load(id: u32, url: String) {
        let _ = (id, url);
    }

    #[tauri::command]
    pub fn web_address(id: u32) -> Option<String> {
        let _ = id;
        None
    }

    #[tauri::command]
    pub fn web_go(id: u32, step: String) {
        let _ = (id, step);
    }

    #[tauri::command]
    pub fn web_reset() {}
}

#[cfg(test)]
mod tests {
    use super::address;
    use tauri::Url;

    #[test]
    fn the_address_moves_only_inside_the_site_that_loaded() {
        let url = |u: &str| Url::parse(u).unwrap();
        let loaded = url("https://a.com/x");
        assert_eq!(address(&loaded, url("https://a.com/y#z")), url("https://a.com/y#z"));
        for other in ["https://b.com/x", "http://a.com/x", "https://a.com:8443/x"] {
            assert_eq!(address(&loaded, url(other)), loaded, "{other}");
        }
    }
}
