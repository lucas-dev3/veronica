//! The code area of a Windows app over a folder of WSL. Run by hand from WSL:
//! `VERONICA_WSL_REPO='\\wsl.localhost\...' WSLENV=VERONICA_WSL_REPO
//! cargo test --target x86_64-pc-windows-gnu --test codigo_wsl -- --ignored`.
//! The folder is a repository made for this: a commit with `a.txt` and
//! `apagado.txt`, then the first changed, the second removed and `novo.txt` added.

use std::path::Path;
use std::time::Instant;
use veronica_engine::code;

#[test]
#[ignore]
fn a_windows_app_reads_a_repository_of_wsl() {
    let folder = std::env::var("VERONICA_WSL_REPO").expect("VERONICA_WSL_REPO");
    let repo = code::repo(Path::new(&folder), Path::new(r"C:\")).expect("repositório");
    let start = Instant::now();
    repo.trusted().unwrap();
    assert!(!repo.head_name().is_empty());
    assert_eq!(repo.files().unwrap(), ["a.txt", "novo.txt"]);
    let (from, to) = repo.since_head().unwrap();
    let changed: Vec<String> = repo.compare(&from, &to).unwrap().into_iter().map(|c| c.path).collect();
    assert_eq!(changed, ["a.txt", "apagado.txt", "novo.txt"]);
    assert!(repo.patch(&from, &to, "a.txt").unwrap().text.contains("+depois"));
    assert_eq!(repo.read("novo.txt").unwrap().text, "novo\n");
    repo.turn_photo(std::time::Duration::from_secs(15)).unwrap();
    repo.keep(&from, &to).unwrap();
    repo.save("novo.txt", "salvo\n", "novo\n", false).unwrap();
    repo.new_branch("teste").unwrap();
    repo.commit_files(&["novo.txt".into()], "do windows\n\ncom \"aspas\" e ação").unwrap();
    assert_eq!(repo.branches().unwrap().current, "teste");
    assert!(!repo.changes().unwrap().iter().any(|c| c.path == "novo.txt"));
    println!("tudo em {:?}", start.elapsed());
}
