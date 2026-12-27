//! Test-only second reader for the portable, already admitted assertion fixtures.
//! No dependency on a Go executable or on a server's identity/authority machinery.
#![cfg(test)]

use serde::{Deserialize, Deserializer};
use std::collections::{BTreeMap, BTreeSet};
use time::{OffsetDateTime, format_description::well_known::Rfc3339};

fn instant<'de, D: Deserializer<'de>>(input: D) -> Result<OffsetDateTime, D::Error> {
    let raw = String::deserialize(input)?;
    let at = OffsetDateTime::parse(&raw, &Rfc3339).map_err(serde::de::Error::custom)?;
    Ok(at)
}

#[derive(Debug, Deserialize, Eq, PartialEq, Ord, PartialOrd)]
#[serde(deny_unknown_fields)]
struct Event {
    id: String,
    by: String,
    #[serde(deserialize_with = "instant")]
    ts: OffsetDateTime,
    #[serde(default)]
    from: String,
    #[serde(default)]
    to: String,
    #[serde(default)]
    kind: String,
    #[serde(default)]
    withdraws: String,
}

#[derive(Debug, Default, Deserialize, PartialEq)]
#[serde(deny_unknown_fields)]
struct View {
    active: Vec<String>,
    withdrawn: BTreeMap<String, Vec<String>>,
    pending: Vec<String>,
    rejected: Vec<String>,
    conflicts: Vec<String>,
}

#[derive(Deserialize)]
#[serde(deny_unknown_fields)]
struct Case {
    name: String,
    events: Vec<Event>,
    expect: View,
}

fn replay<'a>(events: impl Iterator<Item = &'a Event>) -> View {
    let mut variants = BTreeMap::<_, BTreeSet<_>>::new();
    for e in events {
        variants.entry(&e.id).or_default().insert(e);
    }
    let zero = OffsetDateTime::parse("0001-01-01T00:00:00Z", &Rfc3339).unwrap();
    let mut view = View::default();
    let mut assertions = BTreeMap::new();
    let mut withdrawals = Vec::new();
    for (&id, rows) in &variants {
        if rows.len() != 1 {
            view.conflicts.push(id.clone());
            continue;
        }
        let e = *rows.first().unwrap();
        let edge = [&e.from, &e.to, &e.kind];
        if id.trim().is_empty() || e.by.trim().is_empty() || e.ts == zero {
            view.rejected.push(id.clone());
        } else if e.withdraws.is_empty() && edge.iter().all(|s| !s.trim().is_empty()) {
            assertions.insert(id, e.by.as_str());
        } else if !e.withdraws.trim().is_empty()
            && e.withdraws != *id
            && edge.iter().all(|s| s.is_empty())
        {
            withdrawals.push(e);
        } else {
            view.rejected.push(id.clone());
        }
    }
    for w in withdrawals {
        let target = &w.withdraws;
        if !variants.contains_key(target) {
            view.pending.push(w.id.clone());
        } else if assertions.get(target).copied() == Some(w.by.as_str()) {
            view.withdrawn
                .entry(target.clone())
                .or_default()
                .push(w.id.clone());
        } else {
            view.rejected.push(w.id.clone());
        }
    }
    view.rejected.sort();
    view.active = assertions
        .into_keys()
        .filter(|id| !view.withdrawn.contains_key(*id))
        .cloned()
        .collect();
    view
}

#[test]
fn shared_assertion_vectors() {
    let cases: Vec<Case> =
        serde_json::from_str(include_str!("../../../testdata/assertions.json")).unwrap();
    assert!(!cases.is_empty());
    for Case {
        name,
        events,
        expect,
    } in cases
    {
        assert_eq!(replay(events.iter()), expect, "{name}: original");
        for start in 0..events.len() {
            let shifted = events[start..].iter().chain(&events[..start]);
            assert_eq!(replay(shifted.clone()), expect, "{name}: rotation {start}");
            assert_eq!(
                replay(shifted.rev().chain(&events)),
                expect,
                "{name}: reverse + retry {start}"
            );
        }
    }
}
