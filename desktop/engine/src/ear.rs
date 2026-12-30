//! The program that hears with Parakeet: this same one, started apart with
//! `--ouvir`. It loads the model once and answers each audio, a line for a
//! line, so what is said does not wait for the loading; and a library that
//! aborts, as without memory, does not take the app with it.
use std::ffi::{c_char, c_int, c_void, CStr, CString};
use std::io::{BufRead, Write};
use std::path::Path;

use base64::{engine::general_purpose::STANDARD, Engine as _};
use libloading::Library;

const ASKED: &str = "--ouvir";

/// The arguments that start it, in the folder of the voice: the library and
/// the model by their paths from there.
pub fn args(library: &str, model: &str, threads: &str) -> [String; 4] {
    [ASKED, library, model, threads].map(String::from)
}

/// First thing in the programs that have the engine: hears until its input
/// ends, if that is what this process was started for.
pub fn serve_if_asked() {
    crate::mouth::serve_if_asked();
    let mut args = std::env::args().skip(1);
    if args.next().as_deref() != Some(ASKED) {
        return;
    }
    let (library, model, threads) = (args.next().unwrap_or_default(), args.next().unwrap_or_default(), args.next().and_then(|n| n.parse().ok()).unwrap_or(4));
    let ear = match Ear::open(Path::new(&library), &model, threads) {
        Ok(ear) => ear,
        Err(why) => {
            eprintln!("{why}");
            std::process::exit(1);
        }
    };
    for line in std::io::stdin().lock().lines() {
        let Ok(line) = line else { break };
        let (id, audio) = line.split_once(' ').unwrap_or((&line, ""));
        let (how, text) = match ear.hear(audio) {
            Ok(text) => ("ok", text),
            Err(why) => ("erro", why),
        };
        let text = text.replace(['\r', '\n'], " ");
        let mut out = std::io::stdout().lock();
        if writeln!(out, "{id} {how} {text}").and_then(|()| out.flush()).is_err() {
            break;
        }
    }
    std::process::exit(0);
}

// As in parakeet.h of the whisper.cpp that the voice downloads (b5907).

#[repr(C)]
#[derive(Clone, Copy)]
struct ContextParams {
    use_gpu: bool,
    gpu_device: c_int,
}

#[repr(C)]
#[derive(Clone, Copy)]
struct FullParams {
    strategy: c_int,
    n_threads: c_int,
    offset_ms: c_int,
    duration_ms: c_int,
    no_context: bool,
    audio_ctx: c_int,
    /// Five callbacks, each with its data.
    callbacks: [*mut c_void; 10],
}

type Full = unsafe extern "C" fn(*mut c_void, FullParams, *const f32, c_int) -> c_int;
type FullDefaults = unsafe extern "C" fn(c_int) -> FullParams;
type Segments = unsafe extern "C" fn(*mut c_void) -> c_int;
type Text = unsafe extern "C" fn(*mut c_void, c_int) -> *const c_char;

struct Ear {
    /// Holds the code that the rest points to.
    library: Library,
    _ggml: Library,
    context: *mut c_void,
    threads: c_int,
}

fn load(path: &Path) -> Result<Library, String> {
    // SAFETY: a library of the archive whose sum was checked; what it runs on
    // loading is its own setup.
    #[cfg(windows)]
    let library = unsafe {
        // The ones it needs are beside it, not beside this program.
        use libloading::os::windows::{Library, LOAD_WITH_ALTERED_SEARCH_PATH};
        Library::load_with_flags(path, LOAD_WITH_ALTERED_SEARCH_PATH).map(Into::into)
    };
    #[cfg(not(windows))]
    let library = unsafe { Library::new(path) };
    library.map_err(|e| format!("não deu para abrir {}: {e}", path.display()))
}

impl Ear {
    fn open(at: &Path, model: &str, threads: c_int) -> Result<Ear, String> {
        let full = std::path::absolute(at).map_err(|e| e.to_string())?;
        let library = load(&full)?;
        let ggml = load(&full.with_file_name(format!("{}ggml{}", std::env::consts::DLL_PREFIX, std::env::consts::DLL_SUFFIX)))?;
        let folder = CString::new(at.parent().unwrap_or(at).to_string_lossy().as_bytes()).map_err(|e| e.to_string())?;
        let model = CString::new(model).map_err(|e| e.to_string())?;
        // SAFETY: the signatures are the ones of the headers of this version,
        // and the strings live through the calls.
        let context = unsafe {
            let backends = ggml.get::<unsafe extern "C" fn(*const c_char)>(b"ggml_backend_load_all_from_path\0").map_err(|e| e.to_string())?;
            let defaults = library.get::<unsafe extern "C" fn() -> ContextParams>(b"parakeet_context_default_params\0").map_err(|e| e.to_string())?;
            let init = library.get::<unsafe extern "C" fn(*const c_char, ContextParams) -> *mut c_void>(b"parakeet_init_from_file_with_params\0").map_err(|e| e.to_string())?;
            backends(folder.as_ptr());
            init(model.as_ptr(), defaults())
        };
        if context.is_null() {
            return Err("não deu para carregar o modelo; pode faltar memória".into());
        }
        Ok(Ear { library, _ggml: ggml, context, threads })
    }

    /// What was said in a WAV as the app makes it, in base64.
    fn hear(&self, audio: &str) -> Result<String, String> {
        let wav = STANDARD.decode(audio).map_err(|e| e.to_string())?;
        let samples: Vec<f32> = wav.get(44..).unwrap_or_default().chunks_exact(2).map(|s| f32::from(i16::from_le_bytes([s[0], s[1]])) / 32768.0).collect();
        // SAFETY: as in open; the context is live, used by this thread alone,
        // and the text is copied before the next call.
        unsafe {
            let get = |e: libloading::Error| e.to_string();
            let mut params = self.library.get::<FullDefaults>(b"parakeet_full_default_params\0").map_err(get)?(0);
            params.n_threads = self.threads;
            let full = self.library.get::<Full>(b"parakeet_full\0").map_err(get)?;
            if full(self.context, params, samples.as_ptr(), samples.len() as c_int) != 0 {
                return Err("o modelo não conseguiu ouvir o áudio".into());
            }
            let segments = self.library.get::<Segments>(b"parakeet_full_n_segments\0").map_err(get)?;
            let text = self.library.get::<Text>(b"parakeet_full_get_segment_text\0").map_err(get)?;
            let said = (0..segments(self.context)).map(|i| text(self.context, i)).filter(|t| !t.is_null());
            Ok(said.map(|t| CStr::from_ptr(t).to_string_lossy().into_owned()).collect::<Vec<_>>().join(" "))
        }
    }
}
