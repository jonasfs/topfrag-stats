//! The last step: everything needed is done, and what's left is optional. Each extra says what it
//! gives and what it needs; the Steam ones open their own screens and come back here.

use iced::widget::{button, checkbox, column, container, row, space, text};
use iced::{Alignment, Element, Length, Task};

use super::folders::update_settings;
use super::{Done, Progress, frame, scrolled, windows};
use crate::client;
use crate::icons::{self, Icon};
use crate::rpc::pb;
use crate::style;

use pb::CredentialStatus as Status;
use pb::game_integration::State as Gsi;

/// The extras with screens of their own.
#[derive(Debug, Clone, Copy, PartialEq)]
pub enum Extra {
    SteamKey,
    Downloads,
}

#[derive(Debug, Clone)]
pub enum Msg {
    Loaded(client::Result<Loaded>),
    SetUp(Extra),
    Integration(bool),
    StartAtLogin(bool),
    Offline(bool),
    OfflineSaved(client::Result<()>),
    Finish,
    Saved(client::Result<()>),
    Back,
}

#[derive(Debug, Clone)]
pub struct Loaded {
    settings: pb::Settings,
    key: Status,
    linked: bool,
    login: Status,
    game: Option<pb::GameStatus>,
}

/// The choices made here, kept while an extra's own screen is open.
#[derive(Debug, Clone, Copy)]
pub struct Choices {
    integration: bool,
    /// None until the setting is known: off for a first install, the backup's after a restore.
    start_at_login: Option<bool>,
}

impl Default for Choices {
    fn default() -> Self {
        Choices { integration: true, start_at_login: None }
    }
}

pub struct Extras {
    loaded: Option<Loaded>,
    pub choices: Choices,
    offline: bool,
    saving: bool,
    error: Option<String>,
}

impl Extras {
    pub fn new(choices: Choices) -> (Self, Task<Msg>) {
        (Extras { loaded: None, choices, offline: false, saving: false, error: None }, load())
    }

    /// Whether a key is saved: downloads need one first.
    pub fn has_key(&self) -> bool {
        self.loaded.as_ref().is_some_and(|l| matches!(l.key, Status::Working | Status::Unverified))
    }

    fn cs2_found(&self) -> bool {
        self.loaded
            .as_ref()
            .and_then(|l| l.game.as_ref())
            .and_then(|g| g.integration.as_ref())
            .is_some_and(|i| i.state() != Gsi::Cs2NotFound && i.state() != Gsi::Unspecified)
    }

    pub fn update(&mut self, msg: Msg) -> (Task<Msg>, Option<Done>) {
        match msg {
            Msg::Loaded(Ok(l)) => {
                self.choices.start_at_login.get_or_insert(l.settings.start_at_login);
                self.offline = l.settings.offline_mode;
                self.loaded = Some(l);
            }
            Msg::Loaded(Err(e)) => self.error = Some(error(&e)),
            Msg::SetUp(e) => return (Task::none(), Some(Done::SetUp(e))),
            Msg::Integration(on) => self.choices.integration = on,
            Msg::StartAtLogin(on) => self.choices.start_at_login = Some(on),
            // Saved at once: the Steam extras need to know.
            Msg::Offline(on) => {
                self.offline = on;
                self.saving = true;
                self.error = None;
                let save = update_settings(pb::Settings { offline_mode: on, ..Default::default() }, "offline_mode");
                return (Task::perform(save, Msg::OfflineSaved), None);
            }
            Msg::OfflineSaved(r) => {
                self.saving = false;
                if let Err(e) = r {
                    self.offline = !self.offline;
                    self.error = Some(error(&e));
                }
            }
            Msg::Finish => {
                self.saving = true;
                self.error = None;
                let integration = self.cs2_found().then_some(self.choices.integration);
                let start_at_login = self.choices.start_at_login.filter(|_| cfg!(windows));
                return (
                    Task::perform(
                        async move {
                            if let Some(on) = integration {
                                update_settings(pb::Settings { game_integration: on, ..Default::default() }, "game_integration").await?;
                            }
                            if let Some(on) = start_at_login {
                                update_settings(pb::Settings { start_at_login: on, ..Default::default() }, "start_at_login").await?;
                            }
                            Ok(())
                        },
                        Msg::Saved,
                    ),
                    None,
                );
            }
            Msg::Saved(Ok(())) => return (Task::none(), Some(Done::Next)),
            Msg::Saved(Err(e)) => {
                self.saving = false;
                self.error = Some(error(&e));
            }
            Msg::Back => return (Task::none(), Some(Done::Back)),
        }
        (Task::none(), None)
    }

    pub fn view(&self, progress: &Progress) -> Element<'_, Msg> {
        let key = self.has_key();
        let (linked, login) = self.loaded.as_ref().map_or((false, false), |l| (l.linked, l.login == Status::Working));
        let open = |e| (self.loaded.is_some() && !self.offline && !self.saving).then_some(Msg::SetUp(e));

        let mut body = column![
            extra(
                "Names, pictures and bans",
                "Players' current Steam names and pictures, and a notice when someone you played with gets banned.",
                "Needs a free Steam API key.",
                state(key, false, open(Extra::SteamKey)),
            ),
            extra(
                "Automatic downloads",
                "Your new matches appear here a few minutes after they end, without downloading them in CS2.",
                if key { "Needs two codes from Steam, and a Steam login." } else { "Needs the Steam API key, two codes from Steam, and a Steam login." },
                state(linked && login, linked, open(Extra::Downloads)),
            ),
        ]
        .spacing(10);

        let mut toggles = column![].spacing(14);
        if self.cs2_found() {
            toggles = toggles.push(toggle(
                self.choices.integration,
                "Let CS2 tell TopFrag Stats when you're in a match",
                "It then stays out of the way only during matches. This adds one small text file to CS2's cfg folder: CS2's own official way to share the score with other programs.",
                Msg::Integration,
            ));
            if self.choices.integration && self.loaded.as_ref().and_then(|l| l.game.as_ref()).is_some_and(|g| g.running) {
                toggles = toggles.push(text("CS2 is running: this takes effect the next time CS2 starts.").size(13).color(style::T_GOLD));
            }
        }
        if windows() {
            toggles = toggles.push(toggle(
                self.choices.start_at_login.unwrap_or(false),
                "Start TopFrag Stats when you sign in to Windows",
                "It waits next to the clock, so new matches are ready when you open it.",
                Msg::StartAtLogin,
            ));
        }
        toggles = toggles.push(toggle(
            self.offline,
            "Never connect to the internet",
            "No Steam extras, and no checks for new versions. Everything from your demos still works.",
            Msg::Offline,
        ));
        body = body.push(container(toggles).padding(16).width(Length::Fill).style(style::card));
        if let Some(line) = progress.line() {
            body = body.push(text(line).size(13).color(style::MUTED));
        }
        if let Some(e) = &self.error {
            body = body.push(text(e).color(style::LOSS_RED));
        }
        let ready = self.loaded.is_some() && !self.saving;
        frame(
            3,
            "You're ready",
            "Your demos are being read, and that's all TopFrag Stats needs. The extras below are optional: set them up now, or any time in Settings.",
            scrolled(body.into()),
            super::footer(Some(Msg::Back), "Open my stats", ready.then_some(Msg::Finish)),
        )
    }
}

/// An extra's card: what it gives, what it needs, and its button or that it's done.
fn extra<'a>(title: &'a str, gives: &'a str, needs: &'a str, state: Element<'a, Msg>) -> Element<'a, Msg> {
    container(
        row![
            column![text(title).font(style::BARLOW).size(20), text(gives).size(15), text(needs).size(13).color(style::MUTED)].spacing(4).width(Length::Fill),
            state,
        ]
        .spacing(24)
        .align_y(Alignment::Center),
    )
    .padding(16)
    .width(Length::Fill)
    .style(style::card)
    .into()
}

fn state<'a>(done: bool, begun: bool, open: Option<Msg>) -> Element<'a, Msg> {
    if done {
        return icons::before(Icon::Check, "Ready", 16.0, style::WIN_GREEN);
    }
    button(text(if begun { "Finish…" } else { "Set up…" })).on_press_maybe(open).padding([10, 18]).style(style::secondary).into()
}

fn toggle<'a>(on: bool, label: &'a str, about: &'a str, msg: fn(bool) -> Msg) -> Element<'a, Msg> {
    column![
        checkbox(on).style(style::check).label(label).on_toggle(msg),
        row![space::horizontal().width(24), text(about).size(13).color(style::MUTED).width(Length::Fill)],
    ]
    .spacing(4)
    .into()
}

fn load() -> Task<Msg> {
    Task::perform(
        async {
            let settings = client::system().get_settings(pb::GetSettingsRequest {}).await?.into_inner().settings.unwrap_or_default();
            let game = client::system().get_status(pb::GetStatusRequest {}).await?.into_inner().game;
            let key = client::steam().get_api_key_status(pb::GetApiKeyStatusRequest {}).await?.into_inner().status();
            let linked = !client::steam().list_linked_accounts(pb::ListLinkedAccountsRequest {}).await?.into_inner().accounts.is_empty();
            let login = client::steam().get_game_coordinator_login(pb::GetGameCoordinatorLoginRequest {}).await?.into_inner().status();
            Ok(Loaded { settings, key, linked, login, game })
        },
        Msg::Loaded,
    )
}

fn error(e: &client::Error) -> String {
    if e.unreachable() { "Can't reach TopFrag Stats' background service.".into() } else { "Couldn't save that. Try again.".into() }
}
