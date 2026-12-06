//! The page `tailsplit-service settings show` prints: rows read from the
//! TailSplit service, with their labels already in the user's language.

use serde_json::Value;

/// A QR code: `width` rows of `width` modules, dark ones `true`.
#[derive(Clone, Debug, PartialEq)]
pub struct Qr {
    pub width: usize,
    pub dark: Vec<bool>,
}

impl Qr {
    pub fn encode(text: &str) -> Option<Qr> {
        let code = qrcode::QrCode::with_error_correction_level(text, qrcode::EcLevel::M).ok()?;
        let dark = code.to_colors().into_iter().map(|c| c == qrcode::Color::Dark).collect();
        Some(Qr { width: code.width(), dark })
    }

    pub fn at(&self, x: usize, y: usize) -> bool {
        self.dark[y * self.width + x]
    }
}

/// One choice of a select row.
#[derive(Clone, Debug, PartialEq)]
pub struct Choice {
    pub value: String,
    pub label: String,
    pub detail: String,
    pub disabled: bool,
}

#[derive(Clone, Debug, PartialEq)]
pub enum Row {
    Section { label: String },
    Info { label: String, value: String },
    Notice { label: String, body: String },
    Busy { label: String },
    Toggle { id: String, label: String, value: bool },
    Button { id: String, label: String, danger: bool, confirm: Option<String> },
    Text { id: String, label: String, value: String, max: usize },
    Link { label: String, url: String, qr: Qr },
    /// A value chosen from `options` in a dialog; `display` names the current one.
    Select { id: String, label: String, value: String, display: String, options: Vec<Choice> },
}

impl Row {
    /// The ID the helper knows the row by, for rows that change something.
    pub fn id(&self) -> Option<&str> {
        match self {
            Row::Toggle { id, .. } | Row::Button { id, .. } | Row::Text { id, .. } | Row::Select { id, .. } => Some(id),
            _ => None,
        }
    }

    /// Rows the focus can rest on: those that do something, and values and
    /// codes, so a long page scrolls to them.
    pub fn focusable(&self) -> bool {
        !matches!(self, Row::Section { .. } | Row::Notice { .. } | Row::Busy { .. })
    }

    pub fn label(&self) -> &str {
        match self {
            Row::Section { label }
            | Row::Info { label, .. }
            | Row::Notice { label, .. }
            | Row::Busy { label }
            | Row::Toggle { label, .. }
            | Row::Button { label, .. }
            | Row::Text { label, .. }
            | Row::Link { label, .. }
            | Row::Select { label, .. } => label,
        }
    }
}

#[derive(Clone, Debug, PartialEq)]
pub struct Page {
    pub rows: Vec<Row>,
    /// Seconds until it is read again.
    pub refresh: f64,
}

/// What a row asks the helper to do.
#[derive(Clone, Debug, PartialEq)]
pub enum Action {
    Set(String, String),
    Press(String),
}

impl Action {
    pub fn id(&self) -> &str {
        match self {
            Action::Set(id, _) | Action::Press(id) => id,
        }
    }

    pub fn args(&self) -> Vec<&str> {
        match self {
            Action::Set(id, value) => vec!["set", id, value],
            Action::Press(id) => vec!["press", id],
        }
    }
}

fn text(row: &Value, key: &str) -> String {
    row.get(key).and_then(Value::as_str).unwrap_or_default().to_string()
}

impl Page {
    /// Reads the page; rows of a type this program does not know are left out.
    pub fn parse(json: &str) -> Result<Page, String> {
        let page: Value = serde_json::from_str(json).map_err(|e| format!("the settings are not valid JSON: {e}"))?;
        let rows = page.get("rows").and_then(Value::as_array).ok_or("the settings have no rows")?;
        let mut out = Vec::with_capacity(rows.len());
        for row in rows {
            let label = text(row, "label");
            let id = text(row, "id");
            let needs_id = || if id.is_empty() { Err(format!("the row {label:?} has no id")) } else { Ok(id.clone()) };
            out.push(match row.get("type").and_then(Value::as_str).unwrap_or_default() {
                "section" => Row::Section { label },
                "info" => Row::Info { label, value: text(row, "value") },
                "notice" => Row::Notice { label, body: text(row, "body") },
                "busy" => Row::Busy { label },
                "toggle" => Row::Toggle { id: needs_id()?, label, value: row.get("value").and_then(Value::as_bool).unwrap_or(false) },
                "button" => Row::Button {
                    id: needs_id()?,
                    label,
                    danger: row.get("danger").and_then(Value::as_bool).unwrap_or(false),
                    confirm: Some(text(row, "confirm")).filter(|c| !c.is_empty()),
                },
                "text" => Row::Text {
                    id: needs_id()?,
                    label,
                    value: text(row, "value"),
                    max: row.get("max").and_then(Value::as_u64).map_or(200, |m| m.clamp(1, 2000) as usize),
                },
                "link" => {
                    let url = text(row, "url");
                    let qr = Qr::encode(&url).ok_or_else(|| format!("the link {url:?} does not fit in a QR code"))?;
                    Row::Link { label, url, qr }
                }
                "select" => Row::Select {
                    id: needs_id()?,
                    label,
                    value: text(row, "value"),
                    display: text(row, "display"),
                    options: row
                        .get("options")
                        .and_then(Value::as_array)
                        .map(|options| {
                            options
                                .iter()
                                .map(|o| Choice {
                                    value: text(o, "value"),
                                    label: text(o, "label"),
                                    detail: text(o, "detail"),
                                    disabled: o.get("disabled").and_then(Value::as_bool).unwrap_or(false),
                                })
                                .collect()
                        })
                        .unwrap_or_default(),
                },
                _ => continue,
            });
        }
        let refresh = page.get("refresh").and_then(Value::as_f64).filter(|r| r.is_finite()).map_or(5.0, |r| r.clamp(1.0, 60.0));
        Ok(Page { rows: out, refresh })
    }
}

#[cfg(test)]
mod tests {
    use super::*;

    #[test]
    fn reads_the_helpers_page() {
        let page = Page::parse(
            r#"{"rows":[{"type":"section","label":"Account"},{"type":"notice","label":"Not signed in","body":"Sign in."},
            {"type":"button","id":"login","label":"Sign in"},{"type":"text","id":"add_proxy_rule","label":"Add","max":253},
            {"type":"link","label":"Scan","url":"https://login.tailscale.com/a/1a2b3c"},
            {"type":"toggle","id":"connected","label":"Proxy"},
            {"type":"button","id":"logout","label":"Sign out","danger":true,"confirm":"Sign out?"},
            {"type":"select","id":"mode","label":"Routing","value":"split","display":"Split","options":[
                {"value":"split","label":"Split","detail":"GFWList"},{"value":"global","label":"Global","disabled":true}]},
            {"type":"slider","id":"x","label":"newer"},{"type":"info","label":"Version","value":"0.9.13"}],"refresh":2}"#,
        )
        .unwrap();
        assert_eq!(page.refresh, 2.0);
        assert_eq!(page.rows.len(), 9, "the unknown row is left out");
        assert_eq!(page.rows[3], Row::Text { id: "add_proxy_rule".into(), label: "Add".into(), value: String::new(), max: 253 });
        assert_eq!(page.rows[5], Row::Toggle { id: "connected".into(), label: "Proxy".into(), value: false });
        assert_eq!(page.rows[6], Row::Button { id: "logout".into(), label: "Sign out".into(), danger: true, confirm: Some("Sign out?".into()) });
        let Row::Select { id, value, display, options, .. } = &page.rows[7] else { panic!("a select") };
        assert_eq!((id.as_str(), value.as_str(), display.as_str()), ("mode", "split", "Split"));
        assert_eq!(options.len(), 2);
        assert_eq!(options[0].detail, "GFWList");
        assert!(options[1].disabled && !options[0].disabled);
        let Row::Link { qr, .. } = &page.rows[4] else { panic!("a link") };
        assert!(qr.width >= 21 && qr.dark.len() == qr.width * qr.width && qr.at(0, 0));
        assert!(!page.rows[0].focusable() && page.rows[4].focusable() && page.rows[7].focusable());
        assert_eq!(page.rows[7].id(), Some("mode"));
    }

    #[test]
    fn refuses_what_it_cannot_show() {
        assert!(Page::parse("nope").is_err());
        assert!(Page::parse(r#"{"rows":[{"type":"toggle","label":"x"}]}"#).is_err());
        assert!(Page::parse(r#"{"rows":[{"type":"select","label":"x","options":[]}]}"#).is_err());
        assert_eq!(Page::parse(r#"{"rows":[],"refresh":0}"#).unwrap().refresh, 1.0);
        assert_eq!(Page::parse(r#"{"rows":[]}"#).unwrap().refresh, 5.0);
    }
}
