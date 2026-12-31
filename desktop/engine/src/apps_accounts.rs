//! The accounts of an app. The first has the id of the app; each other one is
//! `<app>_<n>`, and its number is never given again.
use std::path::Path;

use rusqlite::{Connection, OptionalExtension};

use crate::apps;
use crate::apps_servers as servers;
use crate::db::{self, said};

/// Added and not logged in yet: it does not show.
pub const PENDING: i64 = 0;
pub const ACTIVE: i64 = 1;
pub const REMOVED: i64 = 2;

/// With the first one.
const MOST: i64 = 10;

pub struct Row {
    pub id: String,
    pub app: String,
    /// Empty only for a first account never renamed.
    pub name: String,
    pub state: i64,
}

/// The app an id is an account of; itself when it is not one.
pub fn base(id: &str) -> &str {
    match id.rsplit_once('_') {
        Some((app, n)) if !app.is_empty() && !n.is_empty() && n.bytes().all(|b| b.is_ascii_digit()) => app,
        _ => id,
    }
}

/// Whether the app takes more than one account: the programs of the computer
/// have one login, and a server of the user's own is added again instead.
pub fn takes(app: &str) -> bool {
    // The call speaks with one login of ElevenLabs.
    app != apps::ELEVENLABS && (apps::find(app).is_ok() || servers::FORMS.iter().any(|f| f.0 == app))
}

fn rows_where(db: &Connection, filter: &str, value: &str) -> Result<Vec<Row>, String> {
    let sql = format!("select id, app, name, state from app_accounts where {filter} = ?1 order by rowid");
    let mut found = db.prepare(&sql).map_err(said)?;
    let rows = found.query_map([value], |r| Ok(Row { id: r.get(0)?, app: r.get(1)?, name: r.get(2)?, state: r.get(3)? })).map_err(said)?;
    rows.collect::<Result<_, _>>().map_err(said)
}

pub fn get(home: &Path, id: &str) -> Result<Option<Row>, String> {
    Ok(rows_where(&db::open(home)?, "id", id)?.pop())
}

/// The accounts besides the first that are there, the oldest first.
pub fn extras(home: &Path, app: &str) -> Result<Vec<Row>, String> {
    Ok(rows_where(&db::open(home)?, "app", app)?.into_iter().filter(|r| r.state == ACTIVE && r.id != app).collect())
}

/// The name as it is kept, when no other account of the app has it.
fn free_name(db: &Connection, app: &str, id: &str, name: &str) -> Result<String, String> {
    let name = name.split_whitespace().collect::<Vec<_>>().join(" ");
    if name.is_empty() {
        return Err("dê um nome à conta".into());
    }
    if name.chars().count() > 40 {
        return Err("o nome da conta passa de 40 caracteres".into());
    }
    let taken = rows_where(db, "app", app)?.iter().any(|r| r.state == ACTIVE && r.id != id && r.name.to_lowercase() == name.to_lowercase());
    if taken {
        return Err(format!("já existe uma conta \"{name}\" neste app"));
    }
    Ok(name)
}

fn room(db: &Connection, app: &str) -> Result<(), String> {
    let others = rows_where(db, "app", app)?.iter().filter(|r| r.state == ACTIVE && r.id != app).count() as i64;
    if others + 1 >= MOST {
        return Err(format!("este app já tem {MOST} contas"));
    }
    Ok(())
}

/// The id a new account of the app will have once it logs in.
pub fn reserve(home: &Path, app: &str, name: &str) -> Result<String, String> {
    if !takes(app) {
        return Err("este app tem uma conta só".into());
    }
    let db = db::open(home)?;
    let name = free_name(&db, app, "", name)?;
    room(&db, app)?;
    let last: i64 = db.query_row("select coalesce(max(cast(substr(id, length(?1) + 2) as integer)), 1) from app_accounts where app = ?1", [app], |r| r.get(0)).map_err(said)?;
    let id = format!("{app}_{}", (last + 1).max(2));
    db.execute("insert into app_accounts (id, app, name, state) values (?1, ?2, ?3, ?4)", (&id, app, &name, PENDING)).map_err(said)?;
    Ok(id)
}

/// Shows an account that has just logged in. The first one has nothing to do.
pub fn activate(home: &Path, id: &str) -> Result<(), String> {
    let db = db::open(home)?;
    let Some(row) = rows_where(&db, "id", id)?.pop() else { return Ok(()) };
    match row.state {
        PENDING => {
            // Another may have taken the name or the last place meanwhile.
            free_name(&db, &row.app, id, &row.name)?;
            room(&db, &row.app)?;
            db.execute("update app_accounts set state = ?2 where id = ?1", (id, ACTIVE)).map_err(said)?;
            Ok(())
        }
        REMOVED => Err("esta conta foi removida".into()),
        _ => Ok(()),
    }
}

pub fn rename(home: &Path, id: &str, name: &str) -> Result<(), String> {
    let app = base(id);
    if !takes(app) {
        return Err("este app tem uma conta só".into());
    }
    let db = db::open(home)?;
    if id != app && !rows_where(&db, "id", id)?.iter().any(|r| r.state == ACTIVE) {
        return Err("esta conta não existe".into());
    }
    let name = free_name(&db, app, id, name)?;
    db.query_row(
        "insert into app_accounts (id, app, name, state) values (?1, ?2, ?3, ?4) on conflict (id) do update set name = ?3 returning id",
        (id, app, &name, ACTIVE),
        |r| r.get::<_, String>(0),
    )
    .optional()
    .map_err(said)?;
    Ok(())
}

/// Takes away an added account; the first one stays, only logged out.
pub fn remove(home: &Path, id: &str) -> Result<(), String> {
    if id != base(id) {
        db::open(home)?.execute("update app_accounts set state = ?2 where id = ?1", (id, REMOVED)).map_err(said)?;
    }
    Ok(())
}

#[cfg(test)]
mod tests {
    use super::*;
    use crate::apps::tests::home;

    fn add(home: &Path, name: &str) -> String {
        let id = reserve(home, "linear", name).unwrap();
        activate(home, &id).unwrap();
        id
    }

    fn names(home: &Path) -> Vec<(String, String)> {
        extras(home, "linear").unwrap().into_iter().map(|r| (r.id, r.name)).collect()
    }

    #[test]
    fn a_conta_so_aparece_depois_de_entrar() {
        let home = home("conta-reserva");
        let id = reserve(&home, "linear", "  Minha   conta ").unwrap();
        assert_eq!(id, "linear_2");
        assert!(names(&home).is_empty());
        activate(&home, &id).unwrap();
        assert_eq!(names(&home), [("linear_2".to_string(), "Minha conta".to_string())]);
    }

    #[test]
    fn o_nome_tem_de_1_a_40_caracteres_e_nao_se_repete() {
        let home = home("conta-nome");
        add(&home, "á");
        add(&home, &"é".repeat(40));
        assert_eq!(reserve(&home, "linear", "   ").unwrap_err(), "dê um nome à conta");
        assert_eq!(reserve(&home, "linear", &"x".repeat(41)).unwrap_err(), "o nome da conta passa de 40 caracteres");
        assert_eq!(reserve(&home, "linear", "Á").unwrap_err(), "já existe uma conta \"Á\" neste app");
        // In another app the name is free.
        assert_eq!(reserve(&home, "notion", "á").unwrap(), "notion_2");
    }

    #[test]
    fn a_decima_conta_entra_e_a_decima_primeira_nao() {
        let home = home("conta-limite");
        let pending = reserve(&home, "linear", "atrasada").unwrap();
        for n in 2..=10 {
            add(&home, &format!("c{n}"));
        }
        assert_eq!(names(&home).len(), 9);
        assert_eq!(reserve(&home, "linear", "mais uma").unwrap_err(), "este app já tem 10 contas");
        assert_eq!(activate(&home, &pending).unwrap_err(), "este app já tem 10 contas");
    }

    #[test]
    fn o_numero_de_uma_conta_removida_nao_volta() {
        let home = home("conta-numero");
        let first = add(&home, "a");
        remove(&home, &first).unwrap();
        assert!(names(&home).is_empty());
        assert_eq!(activate(&home, &first).unwrap_err(), "esta conta foi removida");
        assert_eq!(reserve(&home, "linear", "a").unwrap(), "linear_3");
    }

    #[test]
    fn dois_pedidos_com_o_mesmo_nome_so_um_entra() {
        let home = home("conta-corrida");
        let one = reserve(&home, "linear", "Trabalho").unwrap();
        let two = reserve(&home, "linear", "trabalho").unwrap();
        activate(&home, &one).unwrap();
        assert_eq!(activate(&home, &two).unwrap_err(), "já existe uma conta \"trabalho\" neste app");
    }

    #[test]
    fn a_primeira_conta_pode_ser_renomeada_e_nao_e_removida() {
        let home = home("conta-primeira");
        rename(&home, "linear", "Trabalho").unwrap();
        rename(&home, "linear", "Firma").unwrap();
        remove(&home, "linear").unwrap();
        let row = get(&home, "linear").unwrap().unwrap();
        assert_eq!((row.name.as_str(), row.state), ("Firma", ACTIVE));
        assert_eq!(reserve(&home, "linear", "firma").unwrap_err(), "já existe uma conta \"firma\" neste app");
        assert_eq!(rename(&home, "linear_9", "x").unwrap_err(), "esta conta não existe");
    }

    #[test]
    fn os_programas_e_os_servidores_proprios_tem_uma_conta_so() {
        let home = home("conta-tipo");
        for app in ["gh", "glab", "mcp-banco-1a2b", "figma", "linear_2"] {
            assert_eq!(reserve(&home, app, "x").unwrap_err(), "este app tem uma conta só", "{app}");
        }
        for app in ["linear", "github", "gitlab", "grafana", "datadog", "kafka"] {
            assert_eq!(reserve(&home, app, "x").unwrap(), format!("{app}_2"));
        }
    }

    #[test]
    fn o_banco_na_versao_21_ganha_a_tabela_das_contas() {
        let home = home("conta-banco-21");
        let db = db::open(&home).unwrap();
        db.execute_batch("drop table app_accounts; update meta set value = '21' where key = 'schema'").unwrap();
        assert_eq!(reserve(&home, "linear", "Pessoal").unwrap(), "linear_2");
    }

    #[test]
    fn o_app_de_uma_conta() {
        assert_eq!(base("linear_2"), "linear");
        for id in ["linear", "mcp-banco-1a2b", "_2", "linear_", "a_b"] {
            assert_eq!(base(id), id);
        }
    }
}
