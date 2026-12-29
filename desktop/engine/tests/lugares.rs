//! Where veronica runs: Windows or a distribution of the WSL.
use std::fs;
use std::path::PathBuf;
use std::process::Command;
use std::sync::mpsc;
use std::time::Duration;

use veronica_engine::place::{self, Remote};

const WAIT: Duration = Duration::from_secs(20);

fn folder(name: &str) -> PathBuf {
    let dir = std::env::temp_dir().join(format!("veronica-lugar-{name}-{}", std::process::id()));
    let _ = fs::remove_dir_all(&dir);
    fs::create_dir_all(&dir).unwrap();
    dir
}

#[test]
fn a_lista_deixa_de_fora_o_docker() {
    let said = "\u{feff}Ubuntu-24.04\r\ndocker-desktop\r\ndocker-desktop-data\r\nDebian\r\n\r\n";
    assert_eq!(place::distros(said.as_bytes()), ["Ubuntu-24.04", "Debian"]);
    let utf16: Vec<u8> = "Ubuntu\r\n".encode_utf16().flat_map(u16::to_le_bytes).collect();
    assert_eq!(place::distros(&utf16), ["Ubuntu"]);
}

#[test]
fn a_pasta_escolhida_no_windows_vira_a_do_linux() {
    let to = |path: &str| place::linux_path("Ubuntu-24.04", path);
    assert_eq!(to(r"\\wsl.localhost\Ubuntu-24.04\home\ana\projeto").unwrap(), "/home/ana/projeto");
    assert_eq!(to(r"\\wsl$\ubuntu-24.04\").unwrap(), "/");
    assert_eq!(to(r"C:\Users\Ana\projeto").unwrap(), "/mnt/c/Users/Ana/projeto");
    assert!(to(r"\\wsl.localhost\Debian\home").unwrap_err().contains("Debian"));
    assert!(to(r"\\servidor\pasta").is_err());
}

#[cfg(unix)]
#[test]
fn o_motor_e_copiado_uma_vez_e_o_antigo_sai() {
    let home = folder("copiar");
    let install = |program: &[u8]| {
        let mut command = Command::new("sh");
        command.args(["-c", place::INSTALL, "sh"]).args(place::install_args(program)).env("HOME", &home);
        let said = place::answer(&mut command, program.to_vec(), WAIT).unwrap();
        PathBuf::from(String::from_utf8(said).unwrap())
    };
    let first = install(b"um");
    assert_eq!(fs::read(&first).unwrap(), b"um");
    assert_eq!(install(b"um"), first);
    let second = install(b"dois");
    assert_ne!(second, first);
    assert_eq!(fs::read(&second).unwrap(), b"dois");
    assert!(!first.exists());
    use std::os::unix::fs::PermissionsExt;
    assert_eq!(fs::metadata(&second).unwrap().permissions().mode() & 0o777, 0o755);
}

#[test]
fn a_janela_fala_com_o_motor_que_roda_a_parte() {
    let home = folder("remoto");
    let mut command = Command::new(env!("CARGO_BIN_EXE_veronica-engine"));
    command.env("VERONICA_HOME", &home);
    let (lines, heard) = mpsc::channel();
    let (end, ended) = mpsc::channel();
    let engine = Remote::start(command, move |line| drop(lines.send(line)), move |why| drop(end.send(why))).unwrap();
    assert!(heard.recv_timeout(WAIT).unwrap().contains(r#""type":"hello""#));
    engine.send(r#"{"id":7,"method":"team.limits"}"#.into());
    loop {
        if heard.recv_timeout(WAIT).unwrap().contains(r#""id":7"#) {
            break;
        }
    }
    engine.close();
    // Closed by the window: nothing to report.
    assert!(ended.recv_timeout(Duration::from_millis(300)).is_err());
}

#[cfg(unix)]
#[test]
fn o_motor_que_cai_diz_o_motivo_e_o_resto_da_saida_e_ignorado() {
    let mut command = Command::new("sh");
    command.args(["-c", "echo bem-vindo; echo '{\"type\":\"hello\"}'; echo 'sem memoria' >&2; exit 3"]);
    let (lines, heard) = mpsc::channel();
    let (end, ended) = mpsc::channel();
    let _engine = Remote::start(command, move |line| drop(lines.send(line)), move |why| drop(end.send(why))).unwrap();
    assert!(ended.recv_timeout(WAIT).unwrap().contains("sem memoria"));
    assert_eq!(heard.try_iter().collect::<Vec<_>>(), [r#"{"type":"hello"}"#]);
}

/// From Windows into a real distribution, with data of its own:
/// `MOTOR=<engine of linux> VERONICA_HOME=/tmp/x DISTRO=<name>`.
#[cfg(windows)]
#[test]
#[ignore]
fn conecta_num_wsl_de_verdade() {
    let program = fs::read(std::env::var("MOTOR").unwrap()).unwrap();
    let distro = std::env::var("DISTRO").unwrap();
    assert!(place::list().contains(&distro));
    std::env::set_var("WSLENV", "VERONICA_HOME/u");
    let command = place::connect(&distro, &program).unwrap();
    let (lines, heard) = mpsc::channel();
    let engine = Remote::start(command, move |line| drop(lines.send(line)), |why| println!("caiu: {why}")).unwrap();
    assert!(heard.recv_timeout(WAIT).unwrap().contains(r#""type":"hello""#));
    engine.send(r#"{"id":7,"method":"team.limits"}"#.into());
    loop {
        let line = heard.recv_timeout(WAIT).unwrap();
        println!("{}", &line[..line.len().min(200)]);
        if line.contains(r#""id":7"#) {
            break;
        }
    }
    engine.close();
}
