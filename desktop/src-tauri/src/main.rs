// The window, the tray and the commands. The engine does the work: see
// ../../engine.
#![cfg_attr(not(debug_assertions), windows_subsystem = "windows")]

mod update;
mod web;
mod window;

use std::fs;
use std::net::IpAddr;
use std::path::PathBuf;
use std::sync::atomic::{AtomicBool, AtomicUsize, Ordering};
use std::sync::{Arc, Mutex};
use std::thread;

use tauri::menu::{Menu, MenuItem};
use tauri::plugin::Plugin;
use tauri::tray::{MouseButton, MouseButtonState, TrayIconBuilder, TrayIconEvent};
use tauri::{AppHandle, Emitter, Manager, State, Url, WebviewUrl, WebviewWindowBuilder, WindowEvent, Wry};
use tauri_plugin_dialog::DialogExt;
use tauri_plugin_opener::OpenerExt;
use veronica_engine::{home, place, Engine};

/// The engine that runs in a distribution of the WSL (build.rs).
const LINUX_ENGINE: &[u8] = include_bytes!(concat!(env!("OUT_DIR"), "/motor-linux"));

enum Motor {
    Here(Engine),
    There(place::Remote),
}

impl Motor {
    fn send(&self, line: String) {
        match self {
            Motor::Here(engine) => engine.send(line),
            Motor::There(engine) => engine.send(line),
        }
    }

    fn close(self) {
        match self {
            Motor::Here(engine) => engine.close(),
            Motor::There(engine) => engine.close(),
        }
    }
}

#[derive(Default)]
struct Running {
    engine: Mutex<Option<Motor>>,
    /// Which start is the current one: an older engine is not listened to.
    start: Arc<AtomicUsize>,
    /// The user's choice: closing the window ends the app.
    close_quits: AtomicBool,
    /// The page was asked whether to end and has not said it heard.
    unanswered: AtomicBool,
}

#[derive(Clone, serde::Serialize)]
#[serde(tag = "kind", rename_all = "camelCase")]
enum ToWindow {
    Line { line: String },
    Ended { failure: Failure },
}

/// Why there is no engine (Failure in the page).
#[derive(Clone, serde::Serialize)]
#[serde(tag = "kind", rename_all = "camelCase")]
enum Failure {
    Stopped { detail: String },
    /// The chosen distribution did not take the engine, or lost it.
    Place { distro: String, detail: String },
}

/// Where the choice of where veronica runs is kept.
fn place_file(app: &AppHandle) -> Result<PathBuf, String> {
    app.path().app_config_dir().map(|dir| dir.join("onde")).map_err(|e| e.to_string())
}

/// The chosen distribution; None runs in this system.
fn chosen(app: &AppHandle) -> Option<String> {
    let distro = fs::read_to_string(place_file(app).ok()?).ok()?;
    Some(distro.trim().to_string()).filter(|d| !d.is_empty())
}

#[derive(serde::Serialize)]
struct Places {
    current: Option<String>,
    distros: Vec<String>,
}

#[tauri::command(async)]
fn places(app: AppHandle) -> Places {
    Places { current: chosen(&app), distros: place::list() }
}

#[tauri::command]
fn set_place(app: AppHandle, distro: Option<String>) -> Result<(), String> {
    let file = place_file(&app)?;
    let dir = file.parent().ok_or("pasta de configuração sem nome")?;
    fs::create_dir_all(dir)
        .and_then(|()| fs::write(&file, distro.unwrap_or_default()))
        .map_err(|e| format!("não deu para guardar a escolha: {e}"))
}

#[tauri::command(async)]
fn engine_start(app: AppHandle, running: State<'_, Running>) -> Result<(), Failure> {
    let mut engine = running.engine.lock().unwrap();
    let start = running.start.fetch_add(1, Ordering::SeqCst) + 1;
    if let Some(old) = engine.take() {
        old.close();
    }
    let current = running.start.clone();
    let window = app.clone();
    let tell = move |what: ToWindow| {
        if current.load(Ordering::SeqCst) == start {
            let _ = window.emit("engine", what);
        }
    };
    *engine = Some(match chosen(&app) {
        None => {
            let home = home::default_home().map_err(|detail| Failure::Stopped { detail })?;
            Motor::Here(Engine::start(home, app.package_info().version.to_string(), move |line| tell(ToWindow::Line { line })))
        }
        Some(distro) => {
            let failed = |detail| Failure::Place { distro: distro.clone(), detail };
            let command = place::connect(&distro, LINUX_ENGINE).map_err(failed)?;
            let (lines, lost, name) = (tell.clone(), tell, distro.clone());
            let remote = place::Remote::start(
                command,
                move |line| lines(ToWindow::Line { line }),
                move |detail| lost(ToWindow::Ended { failure: Failure::Place { distro: name, detail } }),
            );
            Motor::There(remote.map_err(failed)?)
        }
    });
    Ok(())
}

#[tauri::command]
fn engine_send(line: String, running: State<'_, Running>) -> Result<(), String> {
    match running.engine.try_lock() {
        Ok(engine) => match engine.as_ref() {
            Some(engine) => {
                engine.send(line);
                Ok(())
            }
            None => Err("o motor não está rodando".into()),
        },
        Err(_) => Err("o motor está reiniciando".into()),
    }
}

#[tauri::command]
fn set_close_quits(quits: bool, running: State<'_, Running>) {
    running.close_quits.store(quits, Ordering::SeqCst);
}

/// Where on this system an attachment the engine told of is, to be shown in
/// its folder. Only what is at `anexos/<id>/<name>` once every `..` is worked
/// out: the page is not trusted with any other path. Read as text, not as a
/// path of the system that runs this, and written again from the pieces that
/// passed: what is checked is what Windows gets.
fn attachment(distro: Option<&str>, windows: bool, path: &str) -> Option<String> {
    // The root comes from here, never from the rest of the path: a disk, the
    // distribution chosen, or `/`. No server of the network (asking it for a
    // file signs in) and no `\\?\`.
    let (root, rest, separators): (String, &str, &[char]) = match (distro, path.as_bytes()) {
        (Some(distro), _) => (format!(r"\\wsl.localhost\{distro}\"), path.strip_prefix('/')?, &['/']),
        (None, &[disk, b':', b'\\' | b'/', ..]) if windows && disk.is_ascii_alphabetic() => (format!(r"{}:\", disk as char), &path[3..], &['\\', '/']),
        (None, _) if !windows => ("/".into(), path.strip_prefix('/')?, &['/']),
        _ => return None,
    };
    let mut parts = Vec::new();
    for part in rest.split(separators) {
        match part {
            "" | "." => {}
            ".." => {
                parts.pop()?;
            }
            // A separator, a disk or a stream to Windows, which also drops the
            // dots and spaces at the end of a name: `.. ` would be `..`.
            _ if part.contains(|c: char| matches!(c, '/' | '\\' | ':') || c.is_control()) || part.ends_with(['.', ' ']) => return None,
            _ => parts.push(part),
        }
    }
    if parts.len() < 3 || parts[parts.len() - 3] != "anexos" {
        return None;
    }
    let between = if distro.is_some() || windows { r"\" } else { "/" };
    Some(root + &parts.join(between))
}

/// Shows an attachment selected in its folder. Never opens it: it may be a
/// program.
// Async: the file manager may take its time, and the window goes on.
#[tauri::command(async)]
fn reveal(app: AppHandle, path: String) -> Result<(), String> {
    let file = attachment(chosen(&app).as_deref(), cfg!(windows), &path).ok_or("caminho de anexo não permitido")?;
    app.opener().reveal_item_in_dir(file).map_err(|e| format!("não deu para mostrar na pasta: {e}"))
}

/// Links of the conversations open in the browser and nothing else does,
/// except on Linux: there `inside` opens a window of its own in place of the
/// tab (web.rs) of the other systems.
// Async: making a window from a plain command hangs on Windows.
#[tauri::command(async)]
fn open_link(app: AppHandle, url: String, inside: bool) -> Result<(), String> {
    let lower = url.to_ascii_lowercase();
    if !["http://", "https://", "mailto:"].iter().any(|p| lower.starts_with(p)) {
        return Err("link não permitido".into());
    }
    #[cfg(target_os = "linux")]
    if inside && !lower.starts_with("mailto:") {
        return open_window(&app, &url);
    }
    let _ = inside;
    app.opener().open_url(url, None::<&str>).map_err(|e| e.to_string())
}

/// A site of the web: never an address of this computer, where the app's own
/// pages (and their commands) live.
fn outside(url: &Url) -> bool {
    matches!(url.scheme(), "http" | "https")
        && url.host_str().is_some_and(|h| {
            let h = h.trim_end_matches('.');
            let ip = h.trim_start_matches('[').trim_end_matches(']').parse::<IpAddr>().map(|ip| ip.to_canonical());
            h != "localhost" && !h.ends_with(".localhost") && !ip.is_ok_and(|ip| ip.is_loopback() || ip.is_unspecified())
        })
}

/// The window of the links: one, used again. It has the system's title bar,
/// with the site's address there, and none of the app's permissions.
#[cfg(target_os = "linux")]
fn open_window(app: &AppHandle, url: &str) -> Result<(), String> {
    let url = Url::parse(url).ok().filter(outside).ok_or("link não permitido")?;
    let title = url.host_str().unwrap_or_default().to_string();
    if let Some(window) = app.get_webview_window("link") {
        window.navigate(url).map_err(|e| e.to_string())?;
        let _ = window.unminimize();
        return window.set_focus().map_err(|e| e.to_string());
    }
    WebviewWindowBuilder::new(app, "link", WebviewUrl::External(url))
        .title(title)
        .inner_size(1000.0, 720.0)
        .on_navigation(outside)
        .on_page_load(|window, page| {
            let _ = window.set_title(page.url().host_str().unwrap_or_default());
        })
        .build()
        .map(|_| ())
        .map_err(|e| e.to_string())
}

/// The system's window to choose a folder; None when the user gives up.
#[tauri::command]
async fn pick_folder(app: AppHandle) -> Result<Option<String>, String> {
    let distro = chosen(&app);
    let mut dialog = app.dialog().file();
    if let Some(distro) = &distro {
        dialog = dialog.set_directory(format!(r"\\wsl.localhost\{distro}\home"));
    }
    let Some(folder) = dialog.blocking_pick_folder().map(|folder| folder.to_string()) else { return Ok(None) };
    match distro {
        Some(distro) => place::linux_path(&distro, &folder).map(Some),
        None => Ok(Some(folder)),
    }
}

/// A plugin used from here alone: started, with neither its script in the
/// pages nor its commands.
struct Unscripted<P>(P);

impl<P: Plugin<Wry>> Plugin<Wry> for Unscripted<P> {
    fn name(&self) -> &'static str {
        self.0.name()
    }

    fn initialize(&mut self, app: &AppHandle, config: serde_json::Value) -> Result<(), Box<dyn std::error::Error>> {
        self.0.initialize(app, config)
    }
}

fn show(app: &AppHandle) {
    // With pages in tabs the window holds several views, and is asked for as a
    // window alone.
    #[cfg(not(target_os = "linux"))]
    let window = app.get_window("main");
    #[cfg(target_os = "linux")]
    let window = app.get_webview_window("main");
    let Some(window) = window else { return };
    let hidden = !window.is_visible().unwrap_or(true);
    let _ = window.show();
    let _ = window.unminimize();
    let _ = window.set_focus();
    if hidden {
        let _ = app.emit("shown", ());
    }
}

fn end(app: AppHandle) {
    thread::spawn(move || {
        if let Some(engine) = app.state::<Running>().engine.lock().unwrap().take() {
            engine.close();
        }
        app.exit(0);
    });
}

/// Whether the page is to be asked before ending. Not when an earlier question
/// was never heard: a page that stopped answering cannot hold the app open.
fn ask_first(unanswered: &AtomicBool) -> bool {
    !unanswered.swap(true, Ordering::SeqCst)
}

fn quit(app: &AppHandle) {
    if !ask_first(&app.state::<Running>().unanswered) {
        return end(app.clone());
    }
    // From the tray the window may be hidden, and the question is in it.
    show(app);
    if app.emit("ask-quit", ()).is_err() {
        end(app.clone());
    }
}

#[tauri::command]
fn quit_heard(running: State<'_, Running>) {
    running.unanswered.store(false, Ordering::SeqCst);
}

#[tauri::command]
fn quit_confirmed(app: AppHandle) {
    end(app);
}

fn main() {
    // Before the window, that is one alone.
    veronica_engine::ear::serve_if_asked();
    // WSLg gives X no graphics card, and WebKit would compose the page by
    // software: each change of screen costs three times the processor.
    // Without composing, it paints the page straight.
    #[cfg(target_os = "linux")]
    if window::wsl() && std::env::var_os("GDK_BACKEND").is_some_and(|backend| backend == "x11") && std::env::var_os("WEBKIT_DISABLE_COMPOSITING_MODE").is_none() {
        std::env::set_var("WEBKIT_DISABLE_COMPOSITING_MODE", "1");
    }
    let commands: fn(tauri::ipc::Invoke) -> bool = tauri::generate_handler![engine_start, engine_send, open_link, set_close_quits, quit_heard, quit_confirmed, pick_folder, places, set_place, reveal, update::update_check, update::update_install, web::web_tabs, web::web_show, web::web_hide, web::web_close, web::web_go, web::web_load, web::web_address, web::web_reset, window::window_toggle_maximize, window::window_maximized];
    tauri::Builder::default()
        // First: a second launch shows the window instead of a second engine.
        .plugin(tauri_plugin_single_instance::init(|app, _, _| show(app)))
        // Neither puts a script of its own in the pages: in the ones of the
        // tabs it would be refused, breaking their alert, confirm and links.
        .plugin(Unscripted(tauri_plugin_dialog::init()))
        .plugin(tauri_plugin_opener::Builder::new().open_js_links_on_click(false).build())
        .plugin(tauri_plugin_updater::Builder::new().build())
        .plugin(tauri_plugin_autostart::Builder::new().build())
        .manage(Running::default())
        .manage(window::Maximizing::default())
        // The commands are the main window's alone: never of the one that
        // shows other people's sites.
        .invoke_handler(move |invoke| {
            if invoke.message.webview_ref().label() != "main" {
                invoke.resolver.reject("não permitido");
                return true;
            }
            commands(invoke)
        })
        .setup(|app| {
            let dev = app.config().build.dev_url.clone();
            let main = WebviewWindowBuilder::new(app, "main", WebviewUrl::default())
                .title("Veronica")
                .inner_size(1200.0, 760.0)
                .min_inner_size(720.0, 480.0)
                // The app draws its own title bar.
                .decorations(false)
                // Lets the page drag and drop (the order of the spaces): on
                // Windows Tauri's own file drop would swallow it.
                .disable_drag_drop_handler()
                // No F5 or Ctrl+R: a reload restarts the engine, which stops
                // every working agent.
                .browser_accelerator_keys(false)
                // The window stays on the app's own page.
                .on_navigation(move |url| {
                    url.scheme() == "tauri"
                        || url.host_str() == Some("tauri.localhost")
                        || (cfg!(debug_assertions) && dev.as_ref().is_some_and(|d| d.origin() == url.origin()))
                })
                .build()?;
            // With `unstable` (Cargo.toml) the builder does not give the
            // edges of a window with no title bar their resizing; this does.
            main.set_resizable(true)?;

            let open = MenuItem::with_id(app, "open", "Abrir", true, None::<&str>)?;
            let leave = MenuItem::with_id(app, "quit", "Sair", true, None::<&str>)?;
            TrayIconBuilder::new()
                .icon(app.default_window_icon().cloned().expect("the bundle has an icon"))
                .tooltip("Veronica")
                .menu(&Menu::with_items(app, &[&open, &leave])?)
                .show_menu_on_left_click(false)
                .on_menu_event(|app, event| match event.id.as_ref() {
                    "open" => show(app),
                    "quit" => quit(app),
                    _ => {}
                })
                .on_tray_icon_event(|tray, event| {
                    if let TrayIconEvent::Click { button: MouseButton::Left, button_state: MouseButtonState::Up, .. } = event {
                        show(tray.app_handle());
                    }
                })
                .build(app)?;
            Ok(())
        })
        .on_window_event(|window, event| {
            // Closing leaves the agents working, in the tray; the idle ones
            // are let go so the terminal can use them.
            // The window of the links (Linux) closes like any other.
            if window.label() != "main" {
                return;
            }
            if let WindowEvent::CloseRequested { api, .. } = event {
                api.prevent_close();
                // WSLg has no tray, so a hidden window would be lost.
                if !cfg!(windows) || window.state::<Running>().close_quits.load(Ordering::SeqCst) {
                    return quit(window.app_handle());
                }
                let _ = window.hide();
                if let Ok(engine) = window.state::<Running>().engine.try_lock() {
                    if let Some(engine) = engine.as_ref() {
                        engine.send(r#"{"id":0,"method":"release"}"#.into());
                    }
                }
            }
        })
        .run(tauri::generate_context!())
        .expect("a Veronica não abriu");
}

#[cfg(test)]
mod tests {
    use super::*;

    #[test]
    fn a_question_never_heard_is_not_asked_again() {
        let unanswered = AtomicBool::new(false);
        assert!(ask_first(&unanswered));
        assert!(!ask_first(&unanswered));
        // Heard: asked again the next time.
        unanswered.store(false, Ordering::SeqCst);
        assert!(ask_first(&unanswered));
    }

    #[test]
    fn an_attachment_is_shown_only_from_inside_the_attachments() {
        let here = |p: &str| attachment(None, false, p);
        let ok = Some("/home/eu/.config/veronica/anexos/a1/nota.md".to_string());
        assert_eq!(here("/home/eu/.config/veronica/anexos/a1/nota.md"), ok);
        assert_eq!(here("/home/eu/.config/veronica/anexos/a2/../a1/./nota.md"), ok);
        for p in [
            "/home/eu/.config/veronica/chaves.json",
            "/home/eu/.config/veronica/anexos/a1/../../chaves.json",
            "/home/eu/.config/veronica/anexos/a1/../../../.ssh/id_rsa",
            "/home/eu/.config/veronica/anexos",
            "/home/eu/.config/veronica/anexos/a1",
            "/home/eu/anexos/a1/pasta/fundo/arquivo",
            "/../anexos/a1/nota.md",
            "anexos/a1/nota.md",
            "",
        ] {
            assert_eq!(here(p), None, "{p}");
        }
    }

    #[test]
    fn on_windows_an_attachment_is_on_a_disk_and_nowhere_else() {
        let here = |p: &str| attachment(None, true, p);
        let ok = Some(r"C:\Users\eu\veronica\anexos\a1\nota.md".to_string());
        assert_eq!(here(r"C:\Users\eu\veronica\anexos\a1\nota.md"), ok);
        assert_eq!(here("C:/Users/eu/veronica/anexos/a2/../a1/nota.md"), ok);
        // A home given with `/` inside, as VERONICA_HOME may be.
        assert_eq!(here(r"C:/Users/eu/veronica\anexos\a1\nota.md"), ok);
        for p in [
            r"\\?\C:\anexos\a\//host/share/x",
            r"\\?\C:\anexos\a1\nota.md",
            r"\\?\UNC\host\share\anexos\a1\nota.md",
            r"\\host\share\anexos\a1\nota.md",
            "//host/share/anexos/a1/nota.md",
            r"\\.\C:\anexos\a1\nota.md",
            r"C:\anexos\a1\D:secret",
            r"C:\anexos\D:\secret",
            r"C:\anexos\a1\nota.md:fluxo",
            r"C:anexos\a1\nota.md",
            r"\anexos\a1\nota.md",
            "/anexos/a1/nota.md",
            r"C:\anexos\a1\..\..\Windows\x",
            r"C:\anexos\a1\.. \.. \x",
            r"C:\anexos\a1\...",
            r"C:\..\anexos\a1\nota.md",
            "",
        ] {
            assert_eq!(here(p), None, "{p}");
        }
    }

    #[test]
    fn an_attachment_of_the_wsl_is_reached_by_its_network_name() {
        let there = |p: &str| attachment(Some("Ubuntu"), true, p);
        assert_eq!(there("/home/eu/.config/veronica/anexos/a1/nota.md").as_deref(), Some(r"\\wsl.localhost\Ubuntu\home\eu\.config\veronica\anexos\a1\nota.md"));
        assert_eq!(there("//home/eu/anexos/a2/../a1//nota.md").as_deref(), Some(r"\\wsl.localhost\Ubuntu\home\eu\anexos\a1\nota.md"));
        for p in [
            "/home/eu/anexos/a1/../../.ssh/id_rsa",
            "/home/eu/anexos/a1/..\\..\\..\\.ssh\\id_rsa",
            "/home/eu/anexos/a1/.. /.. /x",
            "/home/eu/anexos/a1/D:secret",
            "/../anexos/a1/nota.md",
            r"C:\anexos\a1\nota.md",
            r"\\outro\anexos\a1\nota.md",
            "home/eu/anexos/a1/nota.md",
            "/etc/passwd",
        ] {
            assert_eq!(there(p), None, "{p}");
        }
    }

    #[test]
    fn a_link_inside_only_goes_to_sites_of_the_web() {
        let ok = |u: &str| outside(&Url::parse(u).unwrap());
        assert!(ok("https://example.com/a"));
        for u in ["http://tauri.localhost/", "http://ipc.localhost./x", "http://localhost:1420", "http://127.0.0.1/", "http://127.1.2.3/", "http://0.0.0.0/", "http://[::1]/", "http://[::ffff:127.0.0.1]/", "file:///c:/x", "tauri://localhost/"] {
            assert!(!ok(u), "{u}");
        }
    }
}
