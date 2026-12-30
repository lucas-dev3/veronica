// The maximizing of the main window. Under WSLg a maximized window with no
// title bar is given one by Windows, laid over the app's own and pushing the
// page out of the window. There the window is instead sized to the area that
// maximizing gives, without being maximized.

use std::collections::HashMap;
use std::sync::Mutex;

use tauri::{PhysicalPosition, PhysicalSize, WebviewWindow};

type Place = (PhysicalPosition<i32>, PhysicalSize<u32>);

#[derive(Default)]
pub struct Maximizing {
    /// Where the window was before it filled the screen. None: it does not.
    kept: Mutex<Option<Place>>,
    /// What maximizing gives on each screen already asked.
    #[cfg_attr(not(target_os = "linux"), allow(dead_code))]
    areas: Mutex<HashMap<String, Place>>,
    /// Held while the window changes.
    #[cfg_attr(not(target_os = "linux"), allow(dead_code))]
    turn: Mutex<()>,
}

#[cfg_attr(not(any(target_os = "linux", test)), allow(dead_code))]
fn is_wsl(release: &str) -> bool {
    release.to_ascii_lowercase().contains("microsoft")
}

#[cfg(target_os = "linux")]
pub use wslg::here as wsl;

#[cfg(target_os = "linux")]
mod wslg {
    use std::os::raw::{c_int, c_uint, c_ulong};
    use std::ptr;
    use std::sync::OnceLock;
    use std::thread::sleep;
    use std::time::{Duration, Instant};

    use raw_window_handle::{HasWindowHandle, RawWindowHandle};
    use tauri::{Manager, PhysicalPosition, PhysicalSize, WebviewWindow};
    use x11_dl::xlib::{Display, Xlib};

    use super::{Maximizing, Place};

    /// Whether this Linux is the one of Windows (WSL).
    pub fn here() -> bool {
        static WSL: OnceLock<bool> = OnceLock::new();
        *WSL.get_or_init(|| std::fs::read_to_string("/proc/sys/kernel/osrelease").is_ok_and(|release| super::is_wsl(&release)))
    }

    /// The window as the X server has it. What GTK tells of its place is, for
    /// a while after a change, what was asked and not what WSLg did.
    struct Seen {
        lib: Xlib,
        display: *mut Display,
        window: c_ulong,
    }

    impl Seen {
        /// None when the window is not of X (Wayland).
        fn of(window: &WebviewWindow) -> Option<Seen> {
            let RawWindowHandle::Xlib(handle) = window.window_handle().ok()?.as_raw() else { return None };
            let lib = Xlib::open().ok()?;
            // A connection of its own: GTK's is of the main thread.
            let display = unsafe { (lib.XOpenDisplay)(ptr::null()) };
            (!display.is_null()).then_some(Seen { lib, display, window: handle.window })
        }

        fn place(&self) -> Option<Place> {
            let (mut root, mut child) = (0, 0);
            let (mut x, mut y): (c_int, c_int) = (0, 0);
            let (mut width, mut height, mut border, mut depth): (c_uint, c_uint, c_uint, c_uint) = (0, 0, 0, 0);
            unsafe {
                if (self.lib.XGetGeometry)(self.display, self.window, &mut root, &mut x, &mut y, &mut width, &mut height, &mut border, &mut depth) == 0 {
                    return None;
                }
                // On the screen, not in the frame WSLg puts around it.
                (self.lib.XTranslateCoordinates)(self.display, self.window, root, 0, 0, &mut x, &mut y, &mut child);
            }
            Some((PhysicalPosition::new(x, y), PhysicalSize::new(width, height)))
        }

        /// One step toward a place: the size, then where. WSLg does not move
        /// the window when both are asked at once.
        fn step(&self, (position, size): Place) {
            let now = self.place();
            unsafe {
                if now.is_none_or(|now| now.1 != size) {
                    (self.lib.XResizeWindow)(self.display, self.window, size.width, size.height);
                } else {
                    (self.lib.XMoveWindow)(self.display, self.window, position.x, position.y);
                }
                (self.lib.XFlush)(self.display);
            }
        }
    }

    impl Drop for Seen {
        fn drop(&mut self) {
            unsafe { (self.lib.XCloseDisplay)(self.display) };
        }
    }

    /// Waits for `done`, for `millis` at most.
    fn wait(millis: u64, done: impl Fn() -> bool) -> bool {
        let limit = Instant::now() + Duration::from_millis(millis);
        while !done() {
            if Instant::now() > limit {
                return false;
            }
            sleep(Duration::from_millis(10));
        }
        true
    }

    /// The place a maximized window takes on the window's screen: asked of
    /// the system once a screen, by maximizing for a moment.
    fn area(window: &WebviewWindow, seen: &Seen, state: &Maximizing, before: Place) -> tauri::Result<Place> {
        let screen = window.current_monitor()?;
        let key = screen.as_ref().map(|s| format!("{:?} {:?} {:?}", s.name(), s.position(), s.size())).unwrap_or_default();
        let known = state.areas.lock().unwrap().get(&key).copied();
        if let Some(area) = known {
            return Ok(area);
        }
        window.maximize()?;
        let grown = wait(1200, || window.is_maximized().unwrap_or(false) && seen.place().is_some_and(|now| now.1 != before.1));
        // The last of the sizes it goes through, not the first.
        let mut area = seen.place();
        while wait(120, || seen.place() != area) {
            area = seen.place();
        }
        window.unmaximize()?;
        wait(1200, || !window.is_maximized().unwrap_or(true) && seen.place().is_some_and(|now| now.1 == before.1));
        match area {
            Some(area) if grown => {
                state.areas.lock().unwrap().insert(key, area);
                Ok(area)
            }
            // Not answered: the whole screen, or as it is.
            _ => Ok(screen.map_or(before, |s| (*s.position(), *s.size()))),
        }
    }

    /// False when the window is not of X: the system's maximizing is left.
    pub fn toggle(window: &WebviewWindow) -> tauri::Result<bool> {
        let Some(seen) = Seen::of(window) else { return Ok(false) };
        let state = window.state::<Maximizing>();
        // One at a time: a second click while the first still waits does nothing.
        let Ok(_turn) = state.turn.try_lock() else { return Ok(true) };
        // The locks are let go before anything is asked of the window: the
        // page asks `window_maximized` from the thread that answers it.
        let kept = state.kept.lock().unwrap().take();
        let place = match kept {
            Some(before) => before,
            None => {
                let Some(before) = seen.place() else { return Ok(true) };
                let area = area(window, &seen, &state, before)?;
                *state.kept.lock().unwrap() = Some(before);
                area
            }
        };
        // WSLg at times drops what is asked while it still settles from
        // something before, or undoes it late: asked again until it holds.
        let limit = Instant::now() + Duration::from_millis(3000);
        while Instant::now() < limit {
            if seen.place() != Some(place) {
                seen.step(place);
                // Each step is given its time: asked over and over, nothing is done.
                let sized = seen.place().is_some_and(|now| now.1 == place.1);
                wait(250, || seen.place().is_some_and(|now| if sized { now == place } else { now.1 == place.1 }));
            } else if !wait(250, || seen.place() != Some(place)) {
                break;
            }
        }
        Ok(true)
    }
}

fn toggle(window: &WebviewWindow) -> tauri::Result<()> {
    #[cfg(target_os = "linux")]
    if wslg::here() && wslg::toggle(window)? {
        return Ok(());
    }
    if window.is_maximized()? {
        window.unmaximize()
    } else {
        window.maximize()
    }
}

#[tauri::command]
pub async fn window_toggle_maximize(window: WebviewWindow) -> Result<(), String> {
    // Off the main thread, which the waiting would stop.
    tauri::async_runtime::spawn_blocking(move || toggle(&window).map_err(|e| e.to_string())).await.map_err(|e| e.to_string())?
}

#[tauri::command]
pub fn window_maximized(window: WebviewWindow, state: tauri::State<'_, Maximizing>) -> bool {
    state.kept.lock().unwrap().is_some() || window.is_maximized().unwrap_or(false)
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
