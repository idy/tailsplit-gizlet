use crate::helper::{self, Done};
use crate::page::{Action, Choice, Page, Qr, Row};
use rayui::prelude::*;
use std::collections::{BTreeMap, BTreeSet, VecDeque};
use std::path::PathBuf;
use std::sync::mpsc::{Receiver, TryRecvError};

#[derive(Clone)]
pub enum Msg {
    Activate(String),
    Close,
    Confirm,
    Choose(usize),
    Edit(KeyboardMsg),
}

enum Overlay {
    Confirm { id: String, label: String, question: String, danger: bool },
    Edit { id: String, keyboard: Keyboard },
    Select { id: String, label: String, value: String, options: Vec<Choice> },
}

pub struct Settings {
    helper: PathBuf,
    page: Option<Result<Page, String>>,
    work: Option<Receiver<Done>>,
    asked: f64,
    /// Values set but not yet read back, shown meanwhile.
    pending: BTreeMap<String, String>,
    /// Rows whose action runs, shown with a spinner.
    working: BTreeSet<String>,
    queued: VecDeque<Action>,
    overlay: Option<Overlay>,
    error: Option<(String, f64)>,
}

fn tr(en: &'static str, zh: &'static str) -> &'static str {
    if Strings::current() == Strings::ZH {
        zh
    } else {
        en
    }
}

/// Every character of the Chinese labels this program and
/// `tailsplit-service settings` (cmd/tailsplit-service/page.go) show,
/// pre-seeded before the first frame so no font-atlas rebuild spike occurs on
/// handhelds. A Go test checks that page.go's texts are covered; regenerate
/// with `go test ./cmd/tailsplit-service -run Seed -v`.
pub const SEED_ZH: &str = "        ·、。「」一上下不与个中为义之了二于代以传余作你侧保修先入全公关其内再准出分切列则删到刷前加务动包匹单卡即及取口只可台右号名后含启员命和响器回在地址域备外多失如字存它完定实将局屏己已幕并应延开式当录待快态成或户所手才打扫批择持按换掌接描操支改效数整断新无时是更最有服期未本机条查核格桌检模次正段母永没法流测浏消添源点然照版状率现理用由登的直码确离称移空站符等管系线经络统继续维网置能自节获菜行表要规览认设识试请读调败账走路载输过运返这连迟退选通速部配里重量闭除随需面项（），：；？";

fn seed_text_for(strings: Strings) -> Vec<String> {
    if strings == Strings::ZH {
        vec![SEED_ZH.to_owned()]
    } else {
        Vec::new()
    }
}

impl Settings {
    pub fn new(helper: PathBuf) -> Self {
        Self {
            helper,
            page: None,
            work: None,
            asked: f64::NEG_INFINITY,
            pending: BTreeMap::new(),
            working: BTreeSet::new(),
            queued: VecDeque::new(),
            overlay: None,
            error: None,
        }
    }

    fn send(&mut self, action: Option<Action>, now: f64) {
        self.asked = now;
        self.work = Some(helper::start(self.helper.clone(), action));
    }

    /// Queues `action`. A switch or a choice shows its new value at once
    /// (`optimistic`); a press, a choice or typed text spins its row (`spin`)
    /// until the helper answers.
    fn act(&mut self, action: Action, optimistic: bool, spin: bool, now: f64) {
        if let Action::Set(id, value) = &action {
            if optimistic {
                self.pending.insert(id.clone(), value.clone());
            }
            self.queued.retain(|other| !matches!(other, Action::Set(key, _) if key == id));
        }
        if spin {
            self.working.insert(action.id().to_owned());
        }
        if self.work.is_some() {
            self.queued.push_back(action);
        } else {
            self.send(Some(action), now);
        }
    }

    fn activate(&mut self, id: String, now: f64) {
        if self.working.contains(&id) {
            return;
        }
        let Some(Ok(page)) = &self.page else { return };
        match page.rows.iter().find(|row| row.id() == Some(&id)) {
            Some(Row::Toggle { value, .. }) => {
                let on = self.pending.get(&id).map_or(*value, |v| v == "true");
                self.act(Action::Set(id, (!on).to_string()), true, false, now);
            }
            Some(Row::Button { label, danger, confirm: Some(question), .. }) => {
                self.overlay = Some(Overlay::Confirm { id, question: question.clone(), label: label.clone(), danger: *danger });
            }
            Some(Row::Button { .. }) => self.act(Action::Press(id), false, true, now),
            Some(Row::Text { label, value, max, .. }) => {
                let keyboard = Keyboard::new(label, value).max_len(*max);
                self.overlay = Some(Overlay::Edit { id, keyboard });
            }
            Some(Row::Select { label, value, options, .. }) if !options.is_empty() => {
                let value = self.pending.get(&id).cloned().unwrap_or_else(|| value.clone());
                self.overlay = Some(Overlay::Select { id, label: label.clone(), value, options: options.clone() });
            }
            _ => {}
        }
    }

    fn item(&self, item: &Row) -> Element<Msg> {
        let label = item.label();
        let entry = match item {
            Row::Section { .. } => section(label),
            Row::Busy { .. } => list_row(label).trailing(Trailing::Spinner),
            Row::Notice { body, .. } => {
                let mut lines = vec![text(label).style(Type::BodyStrong).fill_width().wrap()];
                if !body.is_empty() {
                    lines.push(text(body).role(Role::OnSurfaceVariant).wrap().fill_width());
                }
                surface(lines).pad(16.0).gap(6.0).fill_width()
            }
            Row::Info { value, .. } => list_row(label).detail(value),
            Row::Link { url, qr, .. } => {
                let qr = qr.clone();
                let image = custom(move |p, bounds, _| draw_qr(p, bounds, &qr)).size(Size::Fixed(248.0), Size::Fixed(248.0));
                row([
                    image,
                    column([
                        text(label).style(Type::BodyStrong).wrap().fill_width(),
                        text(url).style(Type::Label).role(Role::OnSurfaceVariant).wrap().fill_width(),
                    ])
                    .gap(12.0)
                    .fill_width(),
                ])
                .gap(24.0)
                .align(Align::Center)
                .pad(12.0)
                .fill_width()
            }
            Row::Toggle { id, value, .. } => {
                let on = self.pending.get(id).map_or(*value, |v| v == "true");
                list_row(label).trailing(Trailing::Switch(on))
            }
            Row::Button { danger, .. } => {
                list_row(label).role(if *danger { Role::Error } else { Role::Primary }).trailing(Trailing::Chevron)
            }
            Row::Text { value, .. } => {
                let entry = list_row(label).trailing(Trailing::Chevron);
                if value.is_empty() {
                    entry
                } else {
                    entry.detail(value)
                }
            }
            Row::Select { id, display, options, .. } => {
                let shown = self
                    .pending
                    .get(id)
                    .and_then(|value| options.iter().find(|o| &o.value == value))
                    .map_or(display.as_str(), |o| o.label.as_str());
                list_row(label).detail(shown).trailing(Trailing::Chevron)
            }
        };
        if let Some(id) = item.id() {
            let entry = if self.working.contains(id) { entry.trailing(Trailing::Spinner) } else { entry };
            entry.on_press(Msg::Activate(id.into())).key(("control", id))
        } else if item.focusable() {
            entry.focusable().key(("value", label))
        } else {
            entry.key(("heading", label))
        }
    }
}

impl App for Settings {
    type Msg = Msg;

    fn title(&self) -> String {
        "TailSplit".into()
    }
    fn sounds(&self) -> bool {
        false
    }
    fn seed_text(&self) -> Vec<String> {
        seed_text_for(Strings::current())
    }

    fn view(&self) -> Element<Msg> {
        let items = match &self.page {
            Some(Ok(data)) => data.rows.iter().map(|item| self.item(item)).collect(),
            Some(Err(error)) => {
                vec![self.item(&Row::Notice { label: tr("Can't read the settings", "无法读取设置").into(), body: error.clone() })]
            }
            None => vec![list_row(tr("Reading the settings", "正在读取设置")).trailing(Trailing::Spinner)],
        };
        let body = column([
            column(items).gap(5.0).pad(6.0).fill().scroll(),
            text(tr("Fn  Exit", "Fn  退出")).style(Type::Caption).role(Role::OnSurfaceVariant),
        ])
        .gap(6.0)
        .fill();
        let overlay = match &self.overlay {
            Some(Overlay::Confirm { label, question, danger, .. }) => {
                let prompt = dialog(label, question).action(Strings::current().cancel, Msg::Close).on_back(Msg::Close);
                let prompt = if *danger { prompt.danger(label, Msg::Confirm) } else { prompt.action(label, Msg::Confirm) };
                Some(prompt.into())
            }
            Some(Overlay::Edit { keyboard, .. }) => Some(keyboard.view(Msg::Edit)),
            Some(Overlay::Select { label, value, options, .. }) => Some(select_dialog(label, value, options)),
            None => None,
        };
        page("TailSplit")
            .body(body)
            .overlay(self.error.as_ref().map(|(msg, since)| toast(msg, since.to_bits())))
            .overlay(overlay)
            .into()
    }

    fn update(&mut self, msg: Msg, cx: &mut Cx) {
        match msg {
            Msg::Activate(id) => self.activate(id, cx.now),
            Msg::Close => self.overlay = None,
            Msg::Confirm => {
                if let Some(Overlay::Confirm { id, .. }) = self.overlay.take() {
                    self.act(Action::Press(id), false, true, cx.now);
                }
            }
            Msg::Choose(index) => {
                let chosen = match &self.overlay {
                    Some(Overlay::Select { id, value, options, .. }) => {
                        options.get(index).filter(|c| !c.disabled).map(|c| (id.clone(), value.clone(), c.value.clone()))
                    }
                    _ => None,
                };
                if let Some((id, current, choice)) = chosen {
                    self.overlay = None;
                    if choice != current {
                        self.act(Action::Set(id, choice), true, true, cx.now);
                    }
                }
            }
            Msg::Edit(key) => {
                if let Some(Overlay::Edit { id, keyboard }) = &mut self.overlay {
                    if let Some(event) = keyboard.update(key) {
                        let id = id.clone();
                        self.overlay = None;
                        if let KeyboardEvent::Submit(value) = event {
                            self.act(Action::Set(id, value), false, true, cx.now);
                        }
                    }
                }
            }
        }
    }

    fn tick(&mut self, cx: &mut Cx) -> bool {
        let mut changed = false;
        let done = self.work.as_ref().and_then(|work| match work.try_recv() {
            Ok(done) => Some(done),
            Err(TryRecvError::Disconnected) => Some(Done { failed: None, page: Err("the helper stopped".into()) }),
            Err(TryRecvError::Empty) => None,
        });
        if let Some(done) = done {
            self.work = None;
            if self.queued.is_empty() {
                self.pending.clear();
                self.working.clear();
            }
            if let Some(error) = done.failed {
                self.error = Some((format!("{}{error}", tr("Failed: ", "失败：")), cx.now));
            }
            self.page = Some(done.page);
            changed = true;
        }
        if self.work.is_none() {
            if let Some(action) = self.queued.pop_front() {
                self.send(Some(action), cx.now);
            } else {
                let refresh = match &self.page {
                    Some(Ok(data)) => data.refresh,
                    _ => 3.0,
                };
                if cx.now - self.asked >= refresh {
                    self.send(None, cx.now);
                }
            }
        }
        if self.error.as_ref().is_some_and(|(_, since)| cx.now - since >= 4.0) {
            self.error = None;
            changed = true;
        }
        changed
    }
}

/// The choices of a select row in a dialog: the current one focused and
/// marked, unavailable ones shown but not chosen, B to close.
fn select_dialog(label: &str, value: &str, options: &[Choice]) -> Element<Msg> {
    let focus = options
        .iter()
        .position(|o| o.value == value && !o.disabled)
        .or_else(|| options.iter().position(|o| !o.disabled));
    let rows: Vec<Element<Msg>> = options
        .iter()
        .enumerate()
        .map(|(index, choice)| {
            let mut entry = list_row(&choice.label).trailing(Trailing::Radio(choice.value == value)).key(("choice", index));
            if !choice.detail.is_empty() {
                entry = entry.detail(&choice.detail);
            }
            if choice.disabled {
                entry = entry.role(Role::OnSurfaceVariant).focusable();
            } else {
                entry = entry.on_press(Msg::Choose(index));
            }
            if focus == Some(index) {
                entry = entry.autofocus();
            }
            entry
        })
        .collect();
    dialog(label, "").content(column(rows).gap(4.0).fill_width()).on_back(Msg::Close).into()
}

fn draw_qr(painter: &Painter, bounds: Rect, qr: &Qr) {
    let scale = painter.scale;
    let side = bounds.w.min(bounds.h);
    let module = (side * scale / (qr.width + 8) as f32).floor() / scale;
    let snap = |value: f32| (value * scale).round() / scale;
    let left = snap(bounds.cx() - module * qr.width as f32 / 2.0);
    let top = snap(bounds.cy() - module * qr.width as f32 / 2.0);
    painter.rect(bounds.x, bounds.y, bounds.w, bounds.h, 0.0, rgb(0xffffff));
    for row in 0..qr.width {
        let y = top + row as f32 * module;
        let mut col = 0;
        while col < qr.width {
            if !qr.at(col, row) {
                col += 1;
                continue;
            }
            let start = col;
            while col < qr.width && qr.at(col, row) {
                col += 1;
            }
            painter.rect(left + start as f32 * module, y, (col - start) as f32 * module, module, 0.0, rgb(0));
        }
    }
}

#[cfg(test)]
mod tests {
    use super::*;

    #[test]
    fn seeds_chinese_strings_only_for_zh() {
        assert!(seed_text_for(Strings::EN).is_empty());
        let zh: String = seed_text_for(Strings::ZH).concat();
        for required in ["无法读取设置", "正在读取设置", "退出", "失败：", "确定", "取消"] {
            for ch in required.chars().filter(|c| !c.is_ascii()) {
                assert!(zh.contains(ch), "missing seeded char {ch:?} from {required:?}");
            }
        }
    }
}
