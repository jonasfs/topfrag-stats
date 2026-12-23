//! The Steam API key, one of the extras: what it gives, how to get one and what to know about it.

use iced::widget::{column, row, text, text_input};
use iced::{Alignment, Element, Task};

use super::{Done, explain, frame, open_page, scrolled};
use crate::client;
use crate::icons::{self, Icon};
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
    Back,
}

pub struct ApiKey {
    /// Asked for on the way to automatic downloads.
    for_downloads: bool,
    status: Option<Status>,
    key: String,
    saving: bool,
    error: Option<String>,
}

impl ApiKey {
    pub fn new(for_downloads: bool) -> (Self, Task<Msg>) {
        let a = ApiKey { for_downloads, status: None, key: String::new(), saving: false, error: None };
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
            Msg::Back => return (Task::none(), Some(Done::Back)),
        }
        (Task::none(), None)
    }

    pub fn view(&self) -> Element<'_, Msg> {
        let mut form = column![
            text("How to get it").font(style::BARLOW).size(20),
            row![
                text("1. Open Steam's API key page. If it asks for a domain name, type localhost.").size(15),
                open_page("Open the page", Msg::GetKey),
            ]
            .spacing(10)
            .align_y(Alignment::Center),
            text("2. Copy the key and paste it here.").size(15),
            text_input("Steam API key (32 letters and digits)", &self.key).style(style::input)
                .on_input(Msg::Key)
                .on_submit(Msg::Save)
                .secure(true)
                .padding(10),
        ]
        .spacing(10);
        if self.has_key() {
            form = form.push(icons::before(Icon::Check, "A key is saved. Enter a new one to replace it.", 16.0, style::WIN_GREEN));
        }
        if let Some(e) = &self.error {
            form = form.push(text(e).color(style::LOSS_RED));
        }
        if self.saving {
            form = form.push(text("Checking the key with Steam…").color(style::SOFT));
        }
        let used: &[&str] = &[
            "Players' current names, pictures and bans.",
            "Your Steam friends list, to tell friends from random teammates.",
            "Finding your new matches, if you set up automatic downloads.",
        ];
        let care = "Treat a key like a password: it can show your trade offers, which scammers look for. TopFrag Stats never asks Steam for them.";
        let safe: &[&str] = &[
            "It can't log in to your account or send your skins to anyone.",
            super::kept(),
            "You can cancel the key on the same Steam page at any time.",
        ];
        let can_save = !self.saving && (!self.key.trim().is_empty() || self.has_key());
        frame(
            3,
            if self.for_downloads { "Automatic downloads: first, a Steam key" } else { "Names, pictures and bans" },
            "Steam gives this information to programs that have a key. A key is free, and it's yours: you create it on Steam's own website.",
            scrolled(column![form, explain(used, care, safe)].spacing(22).into()),
            super::footer(Some(Msg::Back), "Save the key", can_save.then_some(Msg::Save)),
        )
    }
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
