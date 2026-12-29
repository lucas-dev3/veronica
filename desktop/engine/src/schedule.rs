//! O horário de um workflow: cron de 5 campos, no fuso da máquina.

use chrono::{DateTime, Duration, Local, TimeZone, Utc};
use croner::parser::{CronParser, Seconds, Year};
use croner::Cron;

/// O menor intervalo entre dois disparos, em minutos.
const MIN_GAP: i64 = 15;
/// Quantos disparos seguidos são olhados para achar o menor intervalo.
const LOOKED: usize = 200;
/// Um horário perdido há mais que isto é pulado.
const MAX_LATE_DAYS: i64 = 7;

#[derive(Debug, PartialEq, Eq)]
pub enum Due {
    Run,
    Skip,
}

fn read(cron: &str) -> Result<Cron, String> {
    let fields = cron.split_whitespace().count();
    if fields != 5 {
        return Err(format!("o horário precisa de 5 campos (minuto, hora, dia do mês, mês e dia da semana) e veio com {fields}"));
    }
    let parser = CronParser::builder().seconds(Seconds::Disallowed).year(Year::Disallowed).build();
    parser.parse(cron).map_err(|e| format!("horário inválido: {e}"))
}

pub fn check(cron: &str) -> Result<(), String> {
    let cron = read(cron)?;
    // A partir de uma data fixa e sem fuso: a resposta não muda com o dia nem com a máquina.
    let mut at = Utc.with_ymd_and_hms(2026, 1, 1, 0, 0, 0).unwrap();
    let mut last: Option<DateTime<Utc>> = None;
    for _ in 0..LOOKED {
        let Ok(found) = cron.find_next_occurrence(&at, false) else { break };
        if last.is_some_and(|l| found - l < Duration::minutes(MIN_GAP)) {
            return Err(format!("o horário dispara com menos de {MIN_GAP} minutos de intervalo"));
        }
        (last, at) = (Some(found), found);
    }
    last.map(|_| ()).ok_or_else(|| "esse horário nunca chega".into())
}

/// O primeiro horário depois de `after`; None se o cron não é legível.
pub fn next(cron: &str, after: DateTime<Local>) -> Option<DateTime<Local>> {
    read(cron).ok()?.find_next_occurrence(&after, false).ok()
}

/// O que fazer quando `next_due` já passou: roda se algum horário marcado
/// desde então não tem mais de 7 dias.
pub fn due(cron: &str, next_due: DateTime<Local>, now: DateTime<Local>) -> Due {
    let oldest = now - Duration::days(MAX_LATE_DAYS);
    if next_due >= oldest || next(cron, oldest - Duration::seconds(1)).is_some_and(|at| at <= now) {
        Due::Run
    } else {
        Due::Skip
    }
}

#[cfg(test)]
mod tests {
    use super::*;

    fn at(month: u32, day: u32, hour: u32, minute: u32) -> DateTime<Local> {
        Local.with_ymd_and_hms(2026, month, day, hour, minute, 0).unwrap()
    }

    #[test]
    fn aceita_cron_de_5_campos_com_15_minutos_ou_mais() {
        for cron in ["*/15 * * * *", "0 9 * * *", "30 8 * * 1-5", "0 0 29 2 *"] {
            assert_eq!(check(cron), Ok(()), "{cron}");
        }
    }

    #[test]
    fn recusa_o_que_nao_tem_5_campos() {
        for (cron, fields) in [("0 9 * *", 4), ("0 0 9 * * *", 6), ("@daily", 1), ("", 0)] {
            let why = check(cron).unwrap_err();
            assert!(why.contains("5 campos") && why.ends_with(&format!("veio com {fields}")), "{cron}: {why}");
        }
    }

    #[test]
    fn recusa_intervalo_menor_que_15_minutos() {
        // O último caso só encosta na virada do dia: 23:55 e 00:00.
        for cron in ["* * * * *", "*/14 * * * *", "0,10 9 * * *", "0,55 0,23 * * *"] {
            assert_eq!(check(cron).unwrap_err(), "o horário dispara com menos de 15 minutos de intervalo", "{cron}");
        }
    }

    #[test]
    fn recusa_o_campo_fora_do_limite_e_o_dia_que_nao_existe() {
        assert!(check("0 25 * * *").unwrap_err().starts_with("horário inválido"));
        assert!(check("0 0 30 2 *").is_err());
    }

    #[test]
    fn o_proximo_horario_e_o_local_e_vem_depois_do_instante_dado() {
        assert_eq!(next("30 9 * * *", at(3, 10, 8, 0)), Some(at(3, 10, 9, 30)));
        assert_eq!(next("30 9 * * *", at(3, 10, 9, 30)), Some(at(3, 11, 9, 30)));
        assert_eq!(next("isto não é um cron", at(3, 10, 8, 0)), None);
    }

    #[test]
    fn perdido_ha_7_dias_roda() {
        assert_eq!(due("0 9 1 * *", at(5, 1, 9, 0), at(5, 8, 9, 0)), Due::Run);
    }

    #[test]
    fn perdido_ha_mais_de_7_dias_pula() {
        assert_eq!(due("0 9 1 * *", at(5, 1, 9, 0), at(5, 8, 9, 1)), Due::Skip);
    }

    #[test]
    fn o_perdido_mais_recente_e_que_conta() {
        // O primeiro perdido é velho, mas houve outros ontem.
        assert_eq!(due("0 9 * * *", at(4, 1, 9, 0), at(5, 8, 12, 0)), Due::Run);
    }
}
