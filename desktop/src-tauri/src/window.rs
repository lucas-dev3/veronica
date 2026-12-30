// The maximizing of the main window. Under WSLg a maximized window with no
// title bar is given one by Windows, laid over the app's own and pushing the
// page out of the window. There the window is instead sized to the area that
// maximizing gives, without being maximized.

use std::collections::HashMap;
use std::sync::{Mutex, OnceLock};
use std::thread::sleep;
use std::time::{Duration, Instant};

use tauri::{Manager, PhysicalPosition, PhysicalSize, WebviewWindow};

type Place = (PhysicalPosition<i32>, PhysicalSize<u32>);

#[derive(Default)]
pub struct Maximizing {
    /// Where the window was before it filled the screen. None: it does not.
    kept: Mutex<Option<Place>>,
    /// What maximizing gives on each screen already asked.
    areas: Mutex<HashMap<String, Place>>,
    /// Held while the window changes.
    turn: Mutex<()>,
}

/// Whether this Linux is the one of Windows (WSL).
fn wslg() -> bool {
    static WSL: OnceLock<bool> = OnceLock::new();
    *WSL.get_or_init(|| {
        cfg!(target_os = "linux")
            && std::fs::read_to_string("/proc/sys/kernel/osrelease").is_ok_and(|release| is_wsl(&release))
    })
}

fn is_wsl(release: &str) -> bool {
    release.to_ascii_lowercase().contains("microsoft")
}

/// Waits, a little over a second at most, for `done`.
fn wait(done: impl Fn() -> bool) -> bool {
    let limit = Instant::now() + Duration::from_millis(1200);
    while !done() {
        if Instant::now() > limit {
            return false;
        }
        sleep(Duration::from_millis(15));
    }
    true
}

/// The place a maximized window takes on the window's screen: asked of the
/// system once a screen, by maximizing for a moment.
fn area(window: &WebviewWindow, state: &Maximizing, before: Place) -> tauri::Result<Place> {
    let screen = window.current_monitor()?;
    let key = screen.as_ref().map(|s| format!("{:?} {:?} {:?}", s.name(), s.position(), s.size())).unwrap_or_default();
    let known = state.areas.lock().unwrap().get(&key).copied();
    if let Some(area) = known {
        return Ok(area);
    }
    window.maximize()?;
    let grown = wait(|| window.is_maximized().unwrap_or(false) && window.inner_size().is_ok_and(|size| size != before.1));
    let area = (window.inner_position()?, window.inner_size()?);
    window.unmaximize()?;
    wait(|| !window.is_maximized().unwrap_or(true) && window.inner_size().is_ok_and(|size| size == before.1));
    if !grown {
        // Not answered: the whole screen, or as it is.
        return Ok(screen.map_or(before, |s| (*s.position(), *s.size())));
    }
    state.areas.lock().unwrap().insert(key, area);
    Ok(area)
}

fn toggle(window: &WebviewWindow) -> tauri::Result<()> {
    if !wslg() {
        return if window.is_maximized()? { window.unmaximize() } else { window.maximize() };
    }
    let state = window.state::<Maximizing>();
    // One at a time: a second click while the first still waits does nothing.
    let Ok(_turn) = state.turn.try_lock() else { return Ok(()) };
    // The locks are let go before anything is asked of the window: the page
    // asks `window_maximized` from the thread that answers the window.
    let before = state.kept.lock().unwrap().take();
    let (position, size) = match before {
        Some(before) => before,
        None => {
            let before = (window.inner_position()?, window.inner_size()?);
            let area = area(window, &state, before)?;
            *state.kept.lock().unwrap() = Some(before);
            area
        }
    };
    // The place first: asked after the size, WSLg does not move the window.
    window.set_position(position)?;
    window.set_size(size)
}

#[tauri::command]
pub async fn window_toggle_maximize(window: WebviewWindow) -> Result<(), String> {
    // Off the main thread, which the waiting would stop.
    tauri::async_runtime::spawn_blocking(move || toggle(&window).map_err(|e| e.to_string()))
        .await
        .map_err(|e| e.to_string())?
}

#[tauri::command]
pub fn window_maximized(window: WebviewWindow, state: tauri::State<'_, Maximizing>) -> bool {
    if wslg() {
        return state.kept.lock().unwrap().is_some();
    }
    window.is_maximized().unwrap_or(false)
}

#[cfg(test)]
mod tests {
    use super::is_wsl;

    #[test]
    fn tells_wsl_by_the_kernel() {
        assert!(is_wsl("6.6.87.2-microsoft-standard-WSL2\n"));
        assert!(is_wsl("4.4.0-19041-Microsoft"));
        assert!(!is_wsl("6.8.0-45-generic"));
    }
}
