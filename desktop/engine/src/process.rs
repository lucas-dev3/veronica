//! Runs a program of a provider: its lines as they come, a time limit, and
//! a way to stop it with all it started.
use std::io::{BufRead, BufReader, Read};
use std::process::{Child, ChildStdin, Command, Stdio};
use std::sync::atomic::{AtomicBool, Ordering};
use std::sync::mpsc::{self, Receiver, RecvTimeoutError};
use std::sync::{Arc, Mutex};
use std::thread;
use std::time::{Duration, Instant};

/// Who holds it can stop the program and write to it.
#[derive(Clone, Default)]
pub struct Control {
    stop: Arc<AtomicBool>,
    pub input: Arc<Mutex<Option<ChildStdin>>>,
}

impl Control {
    pub fn stop(&self) {
        self.stop.store(true, Ordering::SeqCst);
    }

    /// For what waits on something that is not a program.
    pub fn flag(&self) -> &AtomicBool {
        &self.stop
    }

    pub fn stopped(&self) -> bool {
        self.stop.load(Ordering::SeqCst)
    }
}

pub enum End {
    /// The exit code, when the program ended by itself.
    Done(Option<i32>),
    Stopped,
    TimedOut,
}

pub(crate) fn kill_tree(child: &mut Child) {
    let mut killer;
    #[cfg(windows)]
    {
        killer = Command::new("taskkill");
        killer.args(["/T", "/F", "/PID", &child.id().to_string()]);
        hide(&mut killer);
    }
    #[cfg(not(windows))]
    {
        // The program leads a group of its own.
        killer = Command::new("kill");
        killer.args(["-9", "--", &format!("-{}", child.id())]);
    }
    let _ = killer.stdout(Stdio::null()).stderr(Stdio::null()).status();
    let _ = child.kill();
    let _ = child.wait();
}

/// No console window for a program the app starts.
pub fn hide(command: &mut Command) {
    #[cfg(windows)]
    std::os::windows::process::CommandExt::creation_flags(command, 0x0800_0000);
    #[cfg(unix)]
    std::os::unix::process::CommandExt::process_group(command, 0);
}

pub fn run(command: &mut Command, control: &Control, limit: Duration, mut line: impl FnMut(&str)) -> Result<End, String> {
    let mut running = start(command)?;
    *control.input.lock().unwrap_or_else(|e| e.into_inner()) = running.input();
    let end = running.wait(control, limit, |_, text| line(text));
    control.input.lock().unwrap_or_else(|e| e.into_inner()).take();
    Ok(end)
}

/// Where a line was written.
#[derive(Clone, Copy, PartialEq)]
pub enum Said {
    Out,
    Err,
}

/// A program that was started; one that is let go before its end is killed.
pub struct Running {
    child: Child,
    heard: Receiver<(Said, String)>,
    #[cfg(windows)]
    tie: Option<tie::Tie>,
}

pub fn start(command: &mut Command) -> Result<Running, String> {
    hide(command);
    let mut child = command
        .stdin(Stdio::piped())
        .stdout(Stdio::piped())
        .stderr(Stdio::piped())
        .spawn()
        .map_err(|e| e.to_string())?;
    #[cfg(windows)]
    let tie = tie::Tie::new(&child);
    let (say, heard) = mpsc::channel();
    let outputs: [(Said, Option<Box<dyn Read + Send>>); 2] = [
        (Said::Out, child.stdout.take().map(|o| Box::new(o) as _)),
        (Said::Err, child.stderr.take().map(|o| Box::new(o) as _)),
    ];
    for (at, output) in outputs {
        let Some(output) = output else { continue };
        let say = say.clone();
        thread::spawn(move || {
            let mut output = BufReader::new(output);
            let mut bytes = Vec::new();
            while output.read_until(b'\n', &mut bytes).is_ok_and(|n| n > 0) {
                let _ = say.send((at, String::from_utf8_lossy(&bytes).trim_end().to_string()));
                bytes.clear();
            }
        });
    }
    Ok(Running {
        child,
        heard,
        #[cfg(windows)]
        tie,
    })
}

impl Running {
    /// What the program reads; once, and dropping it is the end of the input.
    pub fn input(&mut self) -> Option<ChildStdin> {
        self.child.stdin.take()
    }

    /// The next line; none when `wait` passes without one, and an error when
    /// the program closed its outputs.
    pub fn line(&self, wait: Duration) -> Result<Option<(Said, String)>, ()> {
        match self.heard.recv_timeout(wait) {
            Ok(line) => Ok(Some(line)),
            Err(RecvTimeoutError::Timeout) => Ok(None),
            Err(RecvTimeoutError::Disconnected) => Err(()),
        }
    }

    pub fn alive(&mut self) -> bool {
        matches!(self.child.try_wait(), Ok(None))
    }

    pub fn wait(mut self, control: &Control, limit: Duration, mut line: impl FnMut(Said, &str)) -> End {
        let start = Instant::now();
        let end = loop {
            if control.stopped() {
                kill_tree(&mut self.child);
                break End::Stopped;
            }
            if start.elapsed() >= limit {
                kill_tree(&mut self.child);
                break End::TimedOut;
            }
            match self.heard.recv_timeout(Duration::from_millis(100)) {
                Ok((at, text)) => line(at, &text),
                Err(RecvTimeoutError::Timeout) => {
                    if let Ok(Some(status)) = self.child.try_wait() {
                        // What is still in the pipes; a program left running
                        // behind must not hold the end.
                        while let Ok((at, text)) = self.heard.recv_timeout(Duration::from_millis(300)) {
                            line(at, &text);
                        }
                        break End::Done(status.code());
                    }
                }
                Err(RecvTimeoutError::Disconnected) => break End::Done(self.child.wait().ok().and_then(|s| s.code())),
            }
        };
        // It ended: what it left running (the browser) is not ours to close.
        #[cfg(windows)]
        if let Some(tie) = self.tie.take() {
            tie.release();
        }
        end
    }
}

impl Drop for Running {
    fn drop(&mut self) {
        if self.alive() {
            kill_tree(&mut self.child);
        }
    }
}

/// A job of Windows: while it is held, the program and what it starts die
/// with the app, however the app ends.
#[cfg(windows)]
pub(crate) mod tie {
    use std::os::windows::io::{AsRawHandle, RawHandle};
    use std::process::Child;

    use windows_sys::Win32::Foundation::{CloseHandle, HANDLE};
    use windows_sys::Win32::System::JobObjects::{
        AssignProcessToJobObject, CreateJobObjectW, JobObjectExtendedLimitInformation, SetInformationJobObject,
        JOBOBJECT_EXTENDED_LIMIT_INFORMATION, JOB_OBJECT_LIMIT_KILL_ON_JOB_CLOSE,
    };

    pub struct Tie(HANDLE);

    // SAFETY: a handle belongs to the process, not to the thread that opened it.
    unsafe impl Send for Tie {}

    fn limit(job: HANDLE, flags: u32) -> bool {
        // SAFETY: a zeroed limit structure is valid, and it is passed with its size.
        unsafe {
            let mut info: JOBOBJECT_EXTENDED_LIMIT_INFORMATION = std::mem::zeroed();
            info.BasicLimitInformation.LimitFlags = flags;
            let size = std::mem::size_of_val(&info) as u32;
            SetInformationJobObject(job, JobObjectExtendedLimitInformation, (&raw const info).cast(), size) != 0
        }
    }

    impl Tie {
        pub fn new(child: &Child) -> Option<Tie> {
            Tie::from_handle(child.as_raw_handle())
        }

        /// `process` is the handle of a running program.
        pub fn from_handle(process: RawHandle) -> Option<Tie> {
            // SAFETY: no name and no attributes; the handle is closed on drop.
            let job = unsafe { CreateJobObjectW(std::ptr::null(), std::ptr::null()) };
            if job.is_null() {
                return None;
            }
            let tie = Tie(job);
            // SAFETY: both handles are live.
            let held = limit(job, JOB_OBJECT_LIMIT_KILL_ON_JOB_CLOSE)
                && unsafe { AssignProcessToJobObject(job, process) } != 0;
            held.then_some(tie)
        }

        /// Lets what still runs go on.
        pub fn release(self) {
            limit(self.0, 0);
        }
    }

    impl Drop for Tie {
        fn drop(&mut self) {
            // SAFETY: the handle is ours and closed once.
            unsafe { CloseHandle(self.0) };
        }
    }

    #[cfg(test)]
    mod tests {
        use super::*;
        use std::process::{Command, Stdio};
        use std::thread::sleep;
        use std::time::Duration;

        fn waiting() -> Child {
            Command::new("ping").args(["-n", "30", "127.0.0.1"]).stdout(Stdio::null()).spawn().unwrap()
        }

        #[test]
        fn o_programa_morre_com_o_app_e_fica_quando_solto() {
            let (mut tied, mut freed) = (waiting(), waiting());
            drop(Tie::new(&tied).expect("sem job")); // as when the app dies
            Tie::new(&freed).expect("sem job").release();
            sleep(Duration::from_millis(500));
            assert!(tied.try_wait().unwrap().is_some());
            assert!(freed.try_wait().unwrap().is_none());
            freed.kill().unwrap();
        }
    }
}
