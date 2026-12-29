//! The code of an agent's folder: what changed, what is in it, and the photos
//! of before and after a turn.
mod common;
use std::fs;
use std::path::{Path, PathBuf};
use std::process::Command;

use common::{put, scratch, team, App};
use serde_json::{json, Value};
use veronica_engine::code::{self, Repo};

fn git(dir: &Path, args: &[&str]) -> String {
    let out = Command::new("git")
        .args(["-c", "user.name=t", "-c", "user.email=t@t", "-c", "init.defaultBranch=main"])
        .args(args)
        .current_dir(dir)
        .output()
        .unwrap();
    assert!(out.status.success(), "git {args:?}: {}", String::from_utf8_lossy(&out.stderr));
    String::from_utf8_lossy(&out.stdout).trim().to_string()
}

/// A repository with one commit: a.txt and .gitignore.
fn project(name: &str) -> PathBuf {
    let dir = scratch(name).join("projeto");
    fs::create_dir_all(&dir).unwrap();
    git(&dir, &["init", "-q"]);
    put(&dir, "a.txt", "um\ndois\n");
    put(&dir, ".gitignore", "segredo\n");
    git(&dir, &["add", "-A"]);
    git(&dir, &["commit", "-qm", "começo"]);
    dir
}

fn open(dir: &Path) -> Repo {
    code::repo(dir, Path::new("/nao-e-a-pasta")).expect("é um repositório")
}

fn paths(changes: &[code::Change]) -> Vec<(&str, &str)> {
    changes.iter().map(|c| (c.status.as_str(), c.path.as_str())).collect()
}

#[test]
fn acha_o_repositorio_por_uma_pasta_de_dentro_e_nunca_o_da_pasta_do_usuario() {
    let dir = project("codigo-achar");
    fs::create_dir_all(dir.join("src/fundo")).unwrap();
    assert_eq!(fs::canonicalize(open(&dir.join("src/fundo")).root).unwrap(), fs::canonicalize(&dir).unwrap());
    assert!(code::repo(&dir, &dir).is_none(), "a raiz é a pasta do usuário");
    assert!(code::repo(&dir.join("nao-existe"), Path::new("/x")).is_none());
}

#[test]
fn as_alteracoes_trazem_o_novo_o_mudado_e_o_apagado_e_nao_o_ignorado() {
    let dir = project("codigo-alteracoes");
    put(&dir, "a.txt", "um\ntrês\nquatro\n");
    put(&dir, "pasta nova/ação.txt", "oi\n");
    put(&dir, "segredo", "x\n");
    fs::remove_file(dir.join(".gitignore")).unwrap();
    put(&dir, ".gitignore", "segredo\n");
    let changes = open(&dir).changes().unwrap();
    assert_eq!(paths(&changes), [("M", "a.txt"), ("A", "pasta nova/ação.txt")]);
    assert_eq!((changes[0].added, changes[0].removed), (2, 1));
}

#[test]
fn ler_nao_mexe_no_indice_nem_no_head() {
    let dir = project("codigo-intacto");
    put(&dir, "a.txt", "outro\n");
    put(&dir, "b.txt", "novo\n");
    let before = (git(&dir, &["status", "--porcelain"]), git(&dir, &["rev-parse", "HEAD"]));
    open(&dir).changes().unwrap();
    assert_eq!((git(&dir, &["status", "--porcelain"]), git(&dir, &["rev-parse", "HEAD"])), before);
}

#[test]
fn um_repositorio_sem_commit_mostra_tudo_como_novo() {
    let dir = scratch("codigo-vazio").join("p");
    fs::create_dir_all(&dir).unwrap();
    git(&dir, &["init", "-q"]);
    put(&dir, "x.txt", "1\n");
    let repo = open(&dir);
    assert_eq!(paths(&repo.changes().unwrap()), [("A", "x.txt")]);
    assert_eq!(repo.head_name(), "main");
}

#[test]
fn a_branch_compara_com_a_base_e_conta_o_nao_commitado() {
    let dir = project("codigo-branch");
    let repo = open(&dir);
    git(&dir, &["checkout", "-qb", "feat"]);
    put(&dir, "feito.txt", "1\n");
    git(&dir, &["add", "-A"]);
    git(&dir, &["commit", "-qm", "feito"]);
    put(&dir, "solto.txt", "2\n");
    assert_eq!(repo.base().as_deref(), Some("main"));
    assert_eq!(paths(&repo.branch("main").unwrap()), [("A", "feito.txt"), ("A", "solto.txt")]);
    assert!(repo.bases().contains(&"main".to_string()));
    // What the base got later is not the branch's.
    git(&dir, &["stash", "-u", "-q"]);
    git(&dir, &["checkout", "-q", "main"]);
    put(&dir, "so-na-main.txt", "3\n");
    git(&dir, &["add", "-A"]);
    git(&dir, &["commit", "-qm", "na main"]);
    git(&dir, &["checkout", "-q", "feat"]);
    assert_eq!(paths(&repo.branch("main").unwrap()), [("A", "feito.txt")]);
    assert!(repo.branch("--output=x").is_err(), "um nome não vira opção");
}

#[test]
fn sem_main_nem_master_nao_ha_base() {
    let dir = project("codigo-sem-base");
    git(&dir, &["branch", "-qm", "outra"]);
    assert_eq!(open(&dir).base(), None);
}

#[test]
fn numa_worktree_tudo_funciona() {
    let dir = project("codigo-worktree");
    let other = dir.parent().unwrap().join("outra");
    git(&dir, &["worktree", "add", "-q", other.to_str().unwrap(), "-b", "w"]);
    put(&other, "a.txt", "mudou\n");
    let repo = open(&other);
    assert_eq!(paths(&repo.changes().unwrap()), [("M", "a.txt")]);
    assert_eq!(repo.head_name(), "w");
}

#[test]
fn o_diff_de_um_arquivo_e_a_lista_dos_arquivos() {
    let dir = project("codigo-arquivos");
    put(&dir, "a.txt", "um\nmudou\n");
    put(&dir, "src/b.rs", "fn b() {}\n");
    put(&dir, "segredo", "x\n");
    let repo = open(&dir);
    let (from, to) = repo.since_head().unwrap();
    let patch = repo.patch(&from, &to, "a.txt").unwrap();
    assert!(patch.text.contains("-dois\n+mudou\n"), "{}", patch.text);
    assert!(!patch.text.contains("src/b.rs"));
    assert_eq!(repo.files().unwrap(), [".gitignore", "a.txt", "src/b.rs"]);
    assert!(repo.patch("--output=x", &to, "a.txt").is_err());
}

#[test]
fn le_so_de_dentro_do_repositorio_e_nao_o_que_e_binario_ou_grande() {
    let dir = project("codigo-ler");
    let outside = dir.parent().unwrap().join("fora.txt");
    fs::write(&outside, "segredo").unwrap();
    fs::write(dir.join("bin"), [0u8, 1, 2]).unwrap();
    fs::write(dir.join("grande"), "a".repeat(code::LARGEST + 1)).unwrap();
    let repo = open(&dir);
    assert_eq!(repo.read("a.txt").unwrap().text, "um\ndois\n");
    assert!(repo.read("bin").unwrap().binary);
    assert!(repo.read("grande").unwrap().large);
    assert!(repo.read("../fora.txt").is_err());
    assert!(repo.read(outside.to_str().unwrap()).is_err());
    assert!(repo.read(".git/config").is_err());
    #[cfg(unix)]
    {
        std::os::unix::fs::symlink(&outside, dir.join("atalho")).unwrap();
        assert!(repo.read("atalho").is_err());
    }
}

#[cfg(unix)]
#[test]
fn nenhum_hook_do_repositorio_roda() {
    use std::os::unix::fs::PermissionsExt;
    let dir = project("codigo-hook");
    let mark = dir.parent().unwrap().join("rodou");
    for hook in ["post-index-change", "reference-transaction"] {
        let file = dir.join(".git/hooks").join(hook);
        put(&dir, &format!(".git/hooks/{hook}"), &format!("#!/bin/sh\ntouch '{}'\n", mark.display()));
        fs::set_permissions(file, fs::Permissions::from_mode(0o755)).unwrap();
    }
    git(&dir, &["config", "diff.external", &format!("touch '{}'", mark.display())]);
    let _ = fs::remove_file(&mark);
    put(&dir, "a.txt", "mudou\n");
    let repo = open(&dir);
    repo.changes().unwrap();
    let (from, to) = repo.since_head().unwrap();
    repo.patch(&from, &to, "a.txt").unwrap();
    repo.keep(&from, &to).unwrap();
    assert!(!mark.exists());
}

#[test]
fn as_fotos_ficam_presas_e_so_as_mais_recentes() {
    let dir = project("codigo-fotos");
    let repo = open(&dir);
    let first = repo.photo().unwrap();
    put(&dir, "a.txt", "depois\n");
    let second = repo.photo().unwrap();
    assert_ne!(first, second);
    assert_eq!(paths(&repo.compare(&first, &second).unwrap()), [("M", "a.txt")]);
    for _ in 0..3 {
        repo.keep_at_most(&first, &second, 2).unwrap();
    }
    assert_eq!(git(&dir, &["for-each-ref", "refs/veronica/"]).lines().count(), 2);
    git(&dir, &["gc", "-q", "--prune=now"]);
    assert_eq!(paths(&repo.compare(&first, &second).unwrap()), [("M", "a.txt")]);
}

/// The team with its work folder in a repository, and the code area on or off.
fn working(name: &str, enabled: bool) -> (PathBuf, App) {
    let root = team(name);
    let work = root.join("work");
    git(&work, &["init", "-q"]);
    put(&work, "a.txt", "um\n");
    git(&work, &["add", "-A"]);
    git(&work, &["commit", "-qm", "começo"]);
    let app = App::open_fake(&root);
    if enabled {
        let db = rusqlite::Connection::open(root.join("home/veronica.db")).unwrap();
        db.execute("insert or replace into meta values ('code', '1')", []).unwrap();
    }
    (root, app)
}

fn say(app: &mut App, text: &str) {
    app.ok("open", json!({"path": "esp/ana"}));
    app.seen.remove("conversation");
    app.ok("send", json!({"path": "esp/ana", "text": text}));
    app.until("fim do turno", |a| a.seen.get("conversation").is_some_and(|c| c["state"] != "trabalhando"));
}

/// The entries of the conversation that have a turn of code.
fn with_code(app: &mut App) -> Vec<Value> {
    app.ok("open", json!({"path": "esp/ana"}));
    let c = app.seen["conversation"].clone();
    let all = c["history"].as_array().into_iter().flatten().chain(c["lines"].as_array().into_iter().flatten());
    all.filter(|l| l.get("code").is_some()).cloned().collect()
}

#[cfg(unix)]
#[test]
fn a_resposta_que_mudou_arquivos_ganha_o_turno_e_continua_ganhando() {
    let (root, mut app) = working("codigo-turno", true);
    say(&mut app, "notas e rode echo oi > novo.txt");
    let found = with_code(&mut app);
    assert_eq!(found.len(), 1, "{found:?}");
    assert_eq!((&found[0]["kind"], &found[0]["code"]["files"]), (&json!("text"), &json!(1)));
    assert_eq!(git(&root.join("work"), &["for-each-ref", "refs/veronica/"]).lines().count(), 1);
    drop(app);
    let mut app = App::open_fake(&root);
    assert_eq!(with_code(&mut app).len(), 1, "depois de reabrir o app");
}

#[test]
fn sem_mudanca_ou_com_a_chave_desligada_nada_e_guardado() {
    let (root, mut app) = working("codigo-turno-igual", true);
    say(&mut app, "notas e rode true");
    assert!(with_code(&mut app).is_empty());
    assert_eq!(git(&root.join("work"), &["for-each-ref", "refs/veronica/"]), "");

    let (root, mut app) = working("codigo-turno-desligado", false);
    say(&mut app, "notas e rode echo oi > novo.txt");
    assert!(with_code(&mut app).is_empty());
    assert_eq!(git(&root.join("work"), &["for-each-ref", "refs/veronica/"]), "");
}

#[cfg(unix)]
#[test]
fn a_foto_que_falha_nao_derruba_o_turno() {
    use std::os::unix::fs::PermissionsExt;
    let (root, mut app) = working("codigo-turno-falha", true);
    // Nothing can be written among git's objects.
    let objects = root.join("work/.git/objects");
    fs::set_permissions(&objects, fs::Permissions::from_mode(0o500)).unwrap();
    say(&mut app, "notas e rode echo oi > novo.txt");
    fs::set_permissions(&objects, fs::Permissions::from_mode(0o755)).unwrap();
    assert_eq!(app.seen["conversation"]["state"], "terminou");
    assert!(with_code(&mut app).is_empty());
}

#[test]
fn a_configuracao_do_repositorio_nao_muda_a_pasta_que_e_lida() {
    let dir = project("codigo-worktree-alheia");
    let outside = dir.parent().unwrap().join("alheia");
    put(&outside, "segredo-de-fora.txt", "x\n");
    git(&dir, &["config", "core.worktree", outside.to_str().unwrap()]);
    put(&dir, "novo.txt", "1\n");
    assert_eq!(paths(&open(&dir).changes().unwrap()), [("A", "novo.txt")]);
}

#[test]
fn um_git_quebrado_nao_leva_ao_repositorio_de_cima() {
    let dir = project("codigo-git-quebrado");
    fs::create_dir_all(dir.join("dentro/.git")).unwrap();
    assert!(open(&dir.join("dentro")).changes().is_err());
}

#[cfg(unix)]
#[test]
fn um_filtro_que_deixa_um_programa_aberto_nao_prende_a_leitura() {
    let dir = project("codigo-filtro-preso");
    git(&dir, &["config", "filter.preso.clean", "sleep 30 >/dev/null & cat"]);
    put(&dir, ".gitattributes", "*.txt filter=preso\n");
    put(&dir, "a.txt", "mudou\n");
    let start = std::time::Instant::now();
    let _ = open(&dir).changes();
    assert!(start.elapsed() < std::time::Duration::from_secs(20));
}

#[test]
fn o_diff_grande_demais_nao_e_mostrado() {
    let dir = project("codigo-diff-grande");
    put(&dir, "a.txt", &"linha\n".repeat(code::LARGEST));
    let repo = open(&dir);
    let (from, to) = repo.since_head().unwrap();
    assert!(repo.patch(&from, &to, "a.txt").unwrap().large);
}

#[test]
fn a_chave_nasce_desligada_e_o_motor_a_guarda() {
    let (root, mut app) = working("codigo-chave", false);
    assert_eq!(app.ok("code.enabled", json!({}))["enabled"], false);
    assert_eq!(app.ok("code.status", json!({"path": "esp/ana"}))["state"], "off");
    app.error("code.view", json!({"path": "esp/ana", "kind": "changes"}));
    assert_eq!(app.ok("code.enabled", json!({"value": true}))["enabled"], true);
    drop(app);
    let mut app = App::open_fake(&root);
    assert_eq!(app.ok("code.status", json!({"path": "esp/ana"}))["state"], "ok");
    app.error("code.status", json!({"path": "esp/ninguem"}));
}

#[cfg(unix)]
#[test]
fn a_tela_le_as_alteracoes_a_branch_os_arquivos_e_um_turno() {
    let (root, mut app) = working("codigo-pedidos", true);
    say(&mut app, "notas e rode echo oi > novo.txt");
    let turn = with_code(&mut app)[0]["code"]["id"].clone();
    put(&root, "work/a.txt", "dois\n");

    let view = app.ok("code.view", json!({"path": "esp/ana", "kind": "changes"}));
    assert_eq!((&view["head"], &view["base"]), (&json!("main"), &json!("main")));
    let files = |v: &Value| v["changes"].as_array().unwrap().iter().map(|c| c["path"].as_str().unwrap().to_string()).collect::<Vec<_>>();
    assert_eq!(files(&view), ["a.txt", "novo.txt"]);
    let diff = app.ok("code.diff", json!({"path": "esp/ana", "from": view["from"], "to": view["to"], "file": "a.txt"}));
    assert!(diff["text"].as_str().unwrap().contains("+dois"));

    let branch = app.ok("code.view", json!({"path": "esp/ana", "kind": "branch"}));
    assert_eq!(files(&branch), ["a.txt", "novo.txt"]);
    let all = app.ok("code.view", json!({"path": "esp/ana", "kind": "files"}));
    assert_eq!(all["files"], json!(["a.txt", "novo.txt"]));
    assert_eq!(app.ok("code.file", json!({"path": "esp/ana", "file": "a.txt"}))["text"], "dois\n");

    // The turn does not take what came after it.
    let then = app.ok("code.view", json!({"path": "esp/ana", "kind": "turn", "turn": turn}));
    assert_eq!(files(&then), ["novo.txt"]);
    app.error("code.view", json!({"path": "esp/bia", "kind": "turn", "turn": turn}));
}

#[test]
fn sem_repositorio_nao_ha_area() {
    let root = team("codigo-sem-repo");
    let mut app = App::open_fake(&root);
    app.ok("code.enabled", json!({"value": true}));
    assert_eq!(app.ok("code.status", json!({"path": "esp/ana"}))["state"], "none");
}

#[cfg(unix)]
#[test]
fn abre_no_vs_code_o_repositorio_e_o_arquivo() {
    use std::os::unix::fs::PermissionsExt;
    let dir = project("codigo-abrir");
    let said = dir.parent().unwrap().join("pedido");
    let fake = dir.parent().unwrap().join("code");
    fs::write(&fake, format!("#!/bin/sh\necho \"$@\" > '{}'\n", said.display())).unwrap();
    fs::set_permissions(&fake, fs::Permissions::from_mode(0o755)).unwrap();
    let repo = open(&dir);
    repo.open_in(Some(fake.clone()), Some("a.txt")).unwrap();
    let root = fs::canonicalize(&dir).unwrap();
    let start = std::time::Instant::now();
    while fs::read_to_string(&said).unwrap_or_default().is_empty() && start.elapsed().as_secs() < 5 {
        std::thread::sleep(std::time::Duration::from_millis(20));
    }
    assert_eq!(fs::read_to_string(&said).unwrap().trim(), format!("{} {}", root.display(), root.join("a.txt").display()));
    assert!(repo.open_in(Some(fake), Some("../fora")).is_err());
    assert!(repo.open_in(None, None).unwrap_err().contains("VS Code"));
}

#[test]
fn a_checagem_de_dono_vale_para_a_propria_pasta_e_nao_para_a_de_cima() {
    let dir = project("codigo-checagem");
    assert!(open(&dir).trusted().is_ok());
    fs::create_dir_all(dir.join("dentro/.git")).unwrap();
    assert!(open(&dir.join("dentro")).trusted().is_err());
}

#[cfg(unix)]
#[test]
fn muitos_avisos_do_git_nao_derrubam_a_foto() {
    let dir = project("codigo-avisos");
    git(&dir, &["config", "core.autocrlf", "input"]);
    for i in 0..200 {
        put(&dir, &format!("arquivo-com-nome-comprido-para-encher-o-aviso-{i}.txt"), "um\r\n");
    }
    assert_eq!(open(&dir).changes().unwrap().len(), 200);
}

#[cfg(unix)]
#[test]
fn um_caminho_que_o_git_nao_le_nao_derruba_o_resto() {
    use std::os::unix::fs::PermissionsExt;
    let dir = project("codigo-ilegivel");
    put(&dir, "novo.txt", "1\n");
    put(&dir, "trancado.txt", "1\n");
    fs::set_permissions(dir.join("trancado.txt"), fs::Permissions::from_mode(0o000)).unwrap();
    assert_eq!(paths(&open(&dir).changes().unwrap()), [("A", "novo.txt")]);

    let dir = project("codigo-repo-vazio-dentro");
    put(&dir, "novo.txt", "1\n");
    fs::create_dir_all(dir.join("outro")).unwrap();
    git(&dir.join("outro"), &["init", "-q"]);
    put(&dir, "outro/x.txt", "1\n");
    assert_eq!(paths(&open(&dir).changes().unwrap()), [("A", "novo.txt")]);
}

#[cfg(unix)]
#[test]
fn a_foto_do_turno_lenta_e_abandonada_e_nao_se_tenta_de_novo() {
    let dir = project("codigo-lento");
    git(&dir, &["config", "filter.lento.clean", "sleep 3; cat"]);
    put(&dir, ".gitattributes", "*.txt filter=lento\n");
    put(&dir, "a.txt", "mudou\n");
    let repo = open(&dir);
    let start = std::time::Instant::now();
    assert!(repo.turn_photo(std::time::Duration::from_secs(1)).is_err());
    assert!(start.elapsed().as_secs() < 3);
    let again = std::time::Instant::now();
    assert!(repo.turn_photo(std::time::Duration::from_secs(1)).is_err());
    assert!(again.elapsed().as_millis() < 500, "não tenta de novo");
    let left: Vec<_> = fs::read_dir(dir.join(".git")).unwrap().filter_map(|e| e.ok()?.file_name().into_string().ok()).filter(|n| n.starts_with("veronica-index")).collect();
    assert!(left.is_empty(), "{left:?}");
}

#[test]
fn os_ignorados_aparecem_a_parte_e_a_pasta_ignorada_se_abre_um_nivel_por_vez() {
    let dir = project("codigo-ignorados");
    put(&dir, ".gitignore", "segredo\ndist/\n");
    put(&dir, "segredo", "x\n");
    put(&dir, "dist/js/app.js", "1\n");
    put(&dir, "dist/a.txt", "2\n");
    let repo = open(&dir);
    assert_eq!(repo.ignored().unwrap(), ["dist/", "segredo"]);
    assert_eq!(repo.folder("dist").unwrap(), ["dist/a.txt", "dist/js/"]);
    for outside in ["..", ".git", "/etc", "a.txt", "nao-existe"] {
        assert!(repo.folder(outside).is_err(), "{outside}");
    }
}

#[test]
fn salvar_so_por_cima_do_que_foi_lido_e_no_mesmo_fim_de_linha() {
    let dir = project("codigo-act-salvar");
    put(&dir, "win.txt", "um\r\ndois\r\n");
    fs::write(dir.join("latin.txt"), b"a\xe7ao\n").unwrap();
    let repo = open(&dir);
    repo.save("a.txt", "novo\n", "um\ndois\n", false).unwrap();
    assert_eq!(fs::read_to_string(dir.join("a.txt")).unwrap(), "novo\n");
    // The editor speaks "\n"; the file stays as it was.
    repo.save("win.txt", "um\ntrês\n", "um\ndois\n", false).unwrap();
    assert_eq!(fs::read_to_string(dir.join("win.txt")).unwrap(), "um\r\ntrês\r\n");
    // Somebody wrote in between.
    put(&dir, "a.txt", "do agente\n");
    assert!(repo.save("a.txt", "meu\n", "novo\n", false).unwrap_err().contains("mudou no disco"));
    assert_eq!(fs::read_to_string(dir.join("a.txt")).unwrap(), "do agente\n");
    repo.save("a.txt", "meu\n", "novo\n", true).unwrap();
    assert_eq!(fs::read_to_string(dir.join("a.txt")).unwrap(), "meu\n");
    // What is not UTF-8 would be spoiled by saving.
    assert!(repo.read("latin.txt").unwrap().locked);
    assert!(repo.save("latin.txt", "x", "", true).is_err());
    for outside in ["../x", ".git/config", "nao-existe.txt"] {
        assert!(repo.save(outside, "x", "", true).is_err(), "{outside}");
    }
}

/// A project with a bare remote beside it.
fn published(name: &str) -> (PathBuf, PathBuf) {
    let dir = project(name);
    let remote = dir.parent().unwrap().join("remoto.git");
    git(dir.parent().unwrap(), &["init", "-q", "--bare", "remoto.git"]);
    git(&dir, &["remote", "add", "origin", remote.to_str().unwrap()]);
    git(&dir, &["config", "user.name", "t"]);
    git(&dir, &["config", "user.email", "t@t"]);
    (dir, remote)
}

#[test]
fn commit_so_do_que_foi_escolhido_com_a_mensagem_inteira() {
    let (dir, _) = published("codigo-act-commit");
    put(&dir, "a.txt", "mudado\n");
    put(&dir, "novo.txt", "n\n");
    put(&dir, "fica.txt", "f\n");
    let repo = open(&dir);
    assert!(repo.commit_files(&["a.txt".into()], "  ").is_err());
    assert!(repo.commit_files(&[], "nada").is_err());
    repo.commit_files(&["a.txt".into(), "novo.txt".into()], "feat: dois\n\ncom corpo -- \"aspas\"").unwrap();
    assert_eq!(git(&dir, &["log", "-1", "--format=%B"]), "feat: dois\n\ncom corpo -- \"aspas\"");
    assert_eq!(git(&dir, &["status", "--porcelain"]), "?? fica.txt");
    fs::remove_file(dir.join("a.txt")).unwrap();
    repo.commit_files(&["a.txt".into()], "apaga").unwrap();
    assert_eq!(git(&dir, &["status", "--porcelain"]), "?? fica.txt");
}

#[test]
fn o_hook_do_repositorio_roda_no_commit_e_a_recusa_dele_e_dita() {
    let (dir, _) = published("codigo-act-hook");
    put(&dir, ".git/hooks/pre-commit", "#!/bin/sh\necho reprovado pelo lint >&2\nexit 1\n");
    Command::new("chmod").args(["+x", ".git/hooks/pre-commit"]).current_dir(&dir).status().unwrap();
    put(&dir, "a.txt", "mudado\n");
    assert!(open(&dir).commit_files(&["a.txt".into()], "x").unwrap_err().contains("reprovado pelo lint"));
}

#[test]
fn branch_criar_trocar_publicar_e_puxar() {
    let (dir, remote) = published("codigo-act-branch");
    let repo = open(&dir);
    let now = repo.branches().unwrap();
    assert_eq!((now.current.as_str(), now.upstream.clone(), now.remote_exists), ("main", None, true));
    repo.push().unwrap();
    assert_eq!(repo.branches().unwrap().upstream.as_deref(), Some("origin/main"));
    repo.new_branch("feat/x").unwrap();
    assert_eq!(repo.head_name(), "feat/x");
    for bad in ["-f", "a b", "", "main", "x..y"] {
        assert!(repo.new_branch(bad).is_err(), "{bad}");
    }
    put(&dir, "b.txt", "b\n");
    repo.commit_files(&["b.txt".into()], "b").unwrap();
    repo.push().unwrap();
    assert!(git(&remote, &["branch", "--list", "feat/x"]).contains("feat/x"));
    put(&dir, "c.txt", "c\n");
    repo.commit_files(&["c.txt".into()], "c").unwrap();
    assert_eq!((repo.branches().unwrap().ahead, repo.branches().unwrap().behind), (1, 0));
    repo.switch("main").unwrap();
    let all = repo.branches().unwrap();
    assert_eq!(all.local, ["feat/x", "main"]);
    assert_eq!(all.remotes, ["origin/feat/x", "origin/main"]);
    assert!(repo.switch("--detach").is_err());
    assert!(repo.switch("nao-existe").is_err());
    // Behind: the remote went ahead.
    git(&dir, &["reset", "-q", "--hard", "HEAD"]);
    repo.switch("feat/x").unwrap();
    git(&dir, &["reset", "-q", "--hard", "HEAD~2"]);
    assert_eq!(repo.branches().unwrap().behind, 1);
    repo.pull().unwrap();
    assert_eq!(repo.branches().unwrap().behind, 0);
    // A change that the switch would run over stops it.
    put(&dir, "b.txt", "local\n");
    assert!(repo.switch("main").is_err() || dir.join("b.txt").exists());
    // Only a remote one: a local branch that follows it.
    git(&dir, &["checkout", "-q", "--", "b.txt"]);
    repo.switch("main").unwrap();
    git(&dir, &["branch", "-qD", "feat/x"]);
    repo.switch("origin/feat/x").unwrap();
    assert_eq!(repo.branches().unwrap().upstream.as_deref(), Some("origin/feat/x"));
}
