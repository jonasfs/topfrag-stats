//! Step 3: the Steam API key, optional. Skipping it, or choosing to use TopFrag Stats offline,
//! first shows what's missing without it.

use iced::widget::{button, column, container, row, text, text_input};
use iced::{Element, Length, Task};

use super::folders::update_settings;
use super::{Done, footer, frame};
use crate::client;
use crate::rpc::pb;
use crate::style;

use pb::CredentialStatus as Status;

const KEY_PAGE: &str = "https://steamcommunity.com/dev/apikey";

#[derive(Debug, Clone)]
pub enum Msg {
    Status(client::Result<Status>),
    Key(String),
    GetKey,
    Save,
    Saved(client::Result<Status>),
    Skip,
    Offline,
    Confirm,
    Confirmed(client::Result<()>),
    Cancel,
    Back,
}

enum Mode {
    Form,
    SkipWarning,
    OfflineWarning,
}

pub struct ApiKey {
    mode: Mode,
    status: Option<Status>,
    key: String,
    saving: bool,
    error: Option<String>,
}

impl ApiKey {
    pub fn new() -> (Self, Task<Msg>) {
        let a = ApiKey { mode: Mode::Form, status: None, key: String::new(), saving: false, error: None };
        let task = Task::perform(
            async {
                let r = client::steam().get_api_key_status(pb::GetApiKeyStatusRequest {}).await?;
                Ok(r.into_inner().status())
            },
            Msg::Status,
        );
        (a, task)
    }

    fn has_key(&self) -> bool {
        matches!(self.status, Some(Status::Working | Status::Unverified))
    }

    pub fn update(&mut self, msg: Msg) -> (Task<Msg>, Option<Done>) {
        match msg {
            Msg::Status(Ok(s)) => self.status = Some(s),
            Msg::Status(Err(_)) => self.status = Some(Status::NotSet),
            Msg::Key(k) => {
                self.key = k;
                self.error = None;
            }
            Msg::GetKey => {
                let _ = open::that_detached(KEY_PAGE);
            }
            Msg::Save => {
                let key = self.key.trim().to_string();
                if key.is_empty() {
                    // A key is already saved: keep it.
                    return (Task::none(), self.has_key().then_some(Done::Next));
                }
                self.saving = true;
                self.error = None;
                return (
                    Task::perform(
                        async move {
                            let r = client::steam().set_api_key(pb::SetApiKeyRequest { api_key: key }).await?;
                            Ok(r.into_inner().status())
                        },
                        Msg::Saved,
                    ),
                    None,
                );
            }
            Msg::Saved(r) => {
                self.saving = false;
                match r {
                    Ok(Status::Working | Status::Unverified) => return (Task::none(), Some(Done::Next)),
                    Ok(_) => self.error = Some("Steam didn't accept this key. Check it on Steam's API key page.".into()),
                    Err(e) => self.error = Some(key_error(&e)),
                }
            }
            Msg::Skip => self.mode = Mode::SkipWarning,
            Msg::Offline => self.mode = Mode::OfflineWarning,
            Msg::Cancel => self.mode = Mode::Form,
            Msg::Confirm => match self.mode {
                Mode::SkipWarning => return (Task::none(), Some(Done::Skip)),
                Mode::OfflineWarning => {
                    self.saving = true;
                    return (
                        Task::perform(
                            update_settings(pb::Settings { offline_mode: true, ..Default::default() }, "offline_mode"),
                            Msg::Confirmed,
                        ),
                        None,
                    );
                }
                Mode::Form => {}
            },
            Msg::Confirmed(Ok(())) => return (Task::none(), Some(Done::Offline)),
            Msg::Confirmed(Err(_)) => {
                self.saving = false;
                self.error = Some("Couldn't turn on offline mode. Try again.".into());
                self.mode = Mode::Form;
            }
            Msg::Back => return (Task::none(), Some(Done::Back)),
        }
        (Task::none(), None)
    }

    pub fn view(&self) -> Element<'_, Msg> {
        match self.mode {
            Mode::Form => self.form(),
            Mode::SkipWarning => warning_screen(
                "Skip the Steam API key?",
                &[
                    "Players show the names from your demos, not their current Steam names, and no avatars.",
                    "No ban badges, and no notification when someone you played with gets banned.",
                    "Custom profile links (steamcommunity.com/id/…) can't be looked up.",
                    "No automatic downloads: only demos you download in CS2, or put in your demo folders, are imported.",
                ],
                "You can add a key any time in Settings → Steam.",
                "Skip anyway",
                self.saving,
            ),
            Mode::OfflineWarning => warning_screen(
                "Use TopFrag Stats offline?",
                &[
                    "TopFrag Stats makes no network requests at all: no Steam data, no automatic downloads and no update checks.",
                    "Your demos are still read and all your stats work.",
                    "Players show the names from your demos, with no avatars or bans.",
                ],
                "You can turn offline mode off any time in Settings.",
                "Use offline",
                self.saving,
            ),
        }
    }

    fn form(&self) -> Element<'_, Msg> {
        let mut body = column![
            text("With a key, TopFrag Stats shows players' current Steam names and avatars, tells you when someone you played with gets banned, and can download your matches automatically.")
                .color(style::MUTED),
            button(crate::icons::after("Get a key on Steam's API key page", crate::icons::Icon::External, 16.0, style::SOFT)).on_press(Msg::GetKey).padding(0).style(style::link),
        ]
        .spacing(14);
        if self.has_key() {
            body = body.push(crate::icons::before(crate::icons::Icon::Check, "A key is saved. Enter a new one to replace it.", 16.0, style::WIN_GREEN));
        }
        body = body
            .push(
                text_input("Steam API key (32 letters and digits)", &self.key).style(style::input)
                    .on_input(Msg::Key)
                    .on_submit(Msg::Save)
                    .secure(true)
                    .padding(10),
            )
            .push(
                text("The key is kept in your system's secure storage and is never shown again.")
                    .size(13)
                    .color(style::MUTED),
            );
        if let Some(e) = &self.error {
            body = body.push(text(e).color(style::LOSS_RED));
        }
        if self.saving {
            body = body.push(text("Checking the key with Steam…").color(style::SOFT));
        }
        let can_save = !self.saving && (!self.key.trim().is_empty() || self.has_key());
        let actions = row![
            button(text("Back")).on_press(Msg::Back).padding([10, 18]).style(style::secondary),
            container(
                row![
                    button(text("Use TopFrag Stats offline")).on_press_maybe((!self.saving).then_some(Msg::Offline)).padding(0).style(style::link),
                    button(text("Skip")).on_press_maybe((!self.saving).then_some(Msg::Skip)).padding([10, 18]).style(style::secondary),
                    button(text("Continue")).on_press_maybe(can_save.then_some(Msg::Save)).padding([10, 18]).style(style::primary),
                ]
                .spacing(12)
                .align_y(iced::Alignment::Center),
            )
            .width(Length::Fill)
            .align_x(iced::alignment::Horizontal::Right),
        ];
        frame(2, "Steam API key", "Optional, but it adds a lot.", body.into(), actions.into())
    }
}

fn warning_screen<'a>(title: &'a str, missing: &[&'a str], later: &'a str, confirm: &'a str, busy: bool) -> Element<'a, Msg> {
    let mut list = column![text("Without it:").color(style::T_GOLD)].spacing(8);
    for m in missing {
        list = list.push(row![text("•").color(style::T_GOLD), text(*m)].spacing(8));
    }
    let body = column![
        container(list).padding(16).width(Length::Fill).style(style::warning),
        text(later).color(style::MUTED),
    ]
    .spacing(14);
    frame(2, title, "", body.into(), footer(Some(Msg::Cancel), confirm, (!busy).then_some(Msg::Confirm)))
}

pub fn key_error(e: &client::Error) -> String {
    match (e.code, e.reason) {
        (_, pb::ErrorReason::ApiKeyInvalid) => "Steam didn't accept this key. Check it on Steam's API key page.".into(),
        (_, pb::ErrorReason::OfflineMode) => "Offline mode is on, so the key can't be checked.".into(),
        (tonic::Code::InvalidArgument, _) => "A Steam API key is 32 letters and digits (0–9, A–F).".into(),
        _ if e.unreachable() => "Can't reach TopFrag Stats' background service.".into(),
        _ => "Couldn't save the key. Try again.".into(),
    }
}
