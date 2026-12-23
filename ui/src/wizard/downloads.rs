//! Step 4: automatic downloads, optional. The account to download for (picked from the
//! players in the demos), its two codes from Steam's help site, then the Game Coordinator login
//! by QR code, ideally with a secondary account.

use iced::futures::{SinkExt, StreamExt};
use iced::task;
use iced::widget::{button, column, container, qr_code, row, text, text_input};
use iced::{Alignment, Element, Length, Task};

use super::{Done, footer, frame};
use crate::client;
use crate::picker::{self, Picker};
use crate::rpc::pb;
use crate::style;

use pb::start_game_coordinator_login_response::Event as LoginEvent;

const CODES_PAGE: &str = "https://help.steampowered.com/en/wizard/HelpWithGameIssue/?appid=730&issueid=128";

#[derive(Debug, Clone)]
pub enum Msg {
    Picker(picker::Msg),
    Existing(client::Result<(Vec<pb::LinkedAccount>, pb::GetGameCoordinatorLoginResponse)>),
    AuthCode(String),
    ShareCode(String),
    GetCodes,
    Link,
    Linked(client::Result<pb::LinkedAccount>),
    ChangeAccount,
    StartLogin,
    Login(client::Result<LoginEvent>),
    LoginEnded,
    LoginStatus(client::Result<pb::GetGameCoordinatorLoginResponse>),
    Continue,
    Skip,
    Confirm,
    Cancel,
    Back,
}

enum Login {
    Idle,
    Starting,
    Qr(qr_code::Data),
    Approve,
    Done { account: String, is_linked: bool },
    Failed(String),
}

pub struct Downloads {
    picker: Picker,
    auth_code: String,
    share_code: String,
    linking: bool,
    linked: Option<pb::LinkedAccount>,
    login: Login,
    login_task: Option<task::Handle>,
    skip_warning: bool,
    error: Option<String>,
}

impl Downloads {
    pub fn new() -> (Self, Task<Msg>) {
        let (picker, load) = Picker::new(None);
        let d = Downloads {
            picker,
            auth_code: String::new(),
            share_code: String::new(),
            linking: false,
            linked: None,
            login: Login::Idle,
            login_task: None,
            skip_warning: false,
            error: None,
        };
        let existing = Task::perform(
            async {
                let accounts = client::steam().list_linked_accounts(pb::ListLinkedAccountsRequest {}).await?.into_inner().accounts;
                let login = client::steam().get_game_coordinator_login(pb::GetGameCoordinatorLoginRequest {}).await?.into_inner();
                Ok((accounts, login))
            },
            Msg::Existing,
        );
        (d, Task::batch([load.map(Msg::Picker), existing]))
    }

    /// The account downloads are set up for: "Who are you?" pre-selects it.
    pub fn linked_account(&self) -> Option<u64> {
        self.linked.as_ref().map(|a| a.steam_id)
    }

    pub fn refresh(&mut self) -> Task<Msg> {
        if self.linked.is_some() {
            return Task::none();
        }
        self.picker.update(picker::Msg::Refresh).map(Msg::Picker)
    }

    pub fn update(&mut self, msg: Msg) -> (Task<Msg>, Option<Done>) {
        match msg {
            Msg::Picker(m) => return (self.picker.update(m).map(Msg::Picker), None),
            Msg::Existing(Ok((accounts, login))) => {
                if self.linked.is_none() {
                    self.linked = accounts.into_iter().next();
                }
                if login.status() == pb::CredentialStatus::Working && matches!(self.login, Login::Idle) {
                    self.login = Login::Done { account: login.account_name, is_linked: login.is_linked_account };
                }
            }
            Msg::Existing(Err(_)) => {}
            Msg::AuthCode(c) => self.auth_code = c,
            Msg::ShareCode(c) => self.share_code = c,
            Msg::GetCodes => {
                let _ = open::that_detached(CODES_PAGE);
            }
            Msg::Link => {
                let Some(p) = self.picker.selected() else { return (Task::none(), None) };
                let req = pb::LinkAccountRequest {
                    steam_id: p.steam_id,
                    auth_code: self.auth_code.trim().to_string(),
                    share_code: self.share_code.trim().to_string(),
                };
                self.linking = true;
                self.error = None;
                return (
                    Task::perform(
                        async move {
                            let r = client::steam().link_account(req).await?;
                            Ok(r.into_inner().account.unwrap_or_default())
                        },
                        Msg::Linked,
                    ),
                    None,
                );
            }
            Msg::Linked(r) => {
                self.linking = false;
                match r {
                    Ok(a) => self.linked = Some(a),
                    Err(e) => self.error = Some(link_error(&e)),
                }
            }
            Msg::ChangeAccount => self.linked = None,
            Msg::StartLogin => {
                self.login = Login::Starting;
                let (task, handle) = Task::run(login_stream(), Msg::Login).chain(Task::done(Msg::LoginEnded)).abortable();
                self.login_task = Some(handle.abort_on_drop());
                return (task, None);
            }
            Msg::Login(Ok(ev)) => {
                self.login = match ev {
                    LoginEvent::QrChallengeUrl(url) => match qr_code::Data::new(url) {
                        Ok(d) => Login::Qr(d),
                        Err(_) => Login::Failed("Couldn't show the QR code.".into()),
                    },
                    LoginEvent::AwaitingMobileConfirmation(_) => Login::Approve,
                    LoginEvent::LoggedInAccount(account) => {
                        self.login = Login::Done { account, is_linked: false };
                        return (login_status(), None);
                    }
                    LoginEvent::Failed(why) => Login::Failed(format!("The login didn't work: {why}")),
                    LoginEvent::SteamGuardPrompt(_) => Login::Failed("Steam asked for a code: use the QR code instead.".into()),
                };
            }
            Msg::Login(Err(e)) => self.login = Login::Failed(login_error(&e)),
            Msg::LoginStatus(Ok(st)) => {
                if let Login::Done { is_linked, .. } = &mut self.login {
                    *is_linked = st.is_linked_account;
                }
            }
            Msg::LoginStatus(Err(_)) => {}
            Msg::LoginEnded => {
                self.login_task = None;
                if matches!(self.login, Login::Starting | Login::Qr(_) | Login::Approve) {
                    self.login = Login::Failed("The login was interrupted. Try again.".into());
                }
            }
            Msg::Continue => return (Task::none(), Some(Done::Next)),
            Msg::Skip => self.skip_warning = true,
            Msg::Cancel => self.skip_warning = false,
            Msg::Confirm => return (Task::none(), Some(Done::Skip)),
            Msg::Back => return (Task::none(), Some(Done::Back)),
        }
        (Task::none(), None)
    }

    pub fn view(&self) -> Element<'_, Msg> {
        if self.skip_warning {
            let body = column![
                container(
                    column![
                        text("Without automatic downloads:").color(style::T_GOLD),
                        text("Only demos you download in CS2's match history, or put in your demo folders, are imported."),
                    ]
                    .spacing(8)
                )
                .padding(16)
                .width(Length::Fill)
                .style(style::warning),
                text("You can set them up any time in Settings → Steam.").color(style::MUTED),
            ]
            .spacing(14);
            return frame(3, "Skip automatic downloads?", "", body.into(), footer(Some(Msg::Cancel), "Skip anyway", Some(Msg::Confirm)));
        }

        let body: Element<'_, Msg> = match &self.linked {
            None => self.account_view(),
            Some(a) => column![self.linked_view(a), self.login_view()].spacing(18).into(),
        };
        let actions = row![
            button(text("Back")).on_press(Msg::Back).padding([10, 18]).style(style::secondary),
            container(
                row![
                    button(text("Skip")).on_press(Msg::Skip).padding([10, 18]).style(style::secondary),
                    button(text("Continue")).on_press_maybe(self.linked.is_some().then_some(Msg::Continue)).padding([10, 18]).style(style::primary),
                ]
                .spacing(12),
            )
            .width(Length::Fill)
            .align_x(iced::alignment::Horizontal::Right),
        ];
        frame(
            3,
            "Automatic downloads",
            "Optional. TopFrag Stats downloads your new matchmaking demos a few minutes after each match, so you don't have to download them in CS2.",
            body,
            actions.into(),
        )
    }

    fn account_view(&self) -> Element<'_, Msg> {
        let can_link = !self.linking
            && self.picker.selected().is_some()
            && !self.auth_code.trim().is_empty()
            && !self.share_code.trim().is_empty();
        let mut codes = column![
            row![
                text("2. Your codes").font(style::BARLOW).size(20),
                button(crate::icons::after("Get both codes on Steam", crate::icons::Icon::External, 16.0, style::SOFT)).on_press(Msg::GetCodes).padding(0).style(style::link),
            ]
            .spacing(12)
            .align_y(Alignment::Center),
            text("On Steam's page, create your game authentication code and copy your most recent match's share code.")
                .size(13)
                .color(style::MUTED),
            text_input("Game authentication code (AAAA-AAAAA-AAAA)", &self.auth_code).style(style::input)
                .on_input(Msg::AuthCode)
                .secure(true)
                .padding(10),
            text_input("Most recent share code (CSGO-xxxxx-xxxxx-xxxxx-xxxxx-xxxxx)", &self.share_code).style(style::input)
                .on_input(Msg::ShareCode)
                .on_submit(Msg::Link)
                .padding(10),
        ]
        .spacing(8);
        if let Some(e) = &self.error {
            codes = codes.push(text(e).color(style::LOSS_RED));
        }
        codes = codes.push(
            button(text(if self.linking { "Checking with Steam…" } else { "Link account" }))
                .on_press_maybe(can_link.then_some(Msg::Link))
                .padding([10, 18])
                .style(style::primary),
        );
        column![
            text("1. Which is your account?").font(style::BARLOW).size(20),
            text("TopFrag Stats downloads its new matches and shows your stats from its side. You can change either later in Settings.")
                .size(13)
                .color(style::MUTED),
            container(self.picker.view().map(Msg::Picker)).height(220),
            codes,
        ]
        .spacing(12)
        .into()
    }

    fn linked_view<'a>(&'a self, a: &'a pb::LinkedAccount) -> Element<'a, Msg> {
        let name = if a.name.is_empty() { a.steam_id.to_string() } else { a.name.clone() };
        let note = if a.download_status() == pb::linked_account::DownloadStatus::SteamUnreachable {
            "Linked. Steam couldn't be reached to check the codes; TopFrag Stats checks them later."
        } else {
            "Linked: TopFrag Stats finds this account's new matches."
        };
        container(
            row![
                column![crate::icons::before(crate::icons::Icon::Check, name, 16.0, style::WIN_GREEN), text(note).size(13).color(style::MUTED)].spacing(2).width(Length::Fill),
                button(text("Change")).on_press(Msg::ChangeAccount).padding(0).style(style::link),
            ]
            .align_y(Alignment::Center),
        )
        .padding(14)
        .width(Length::Fill)
        .style(style::card)
        .into()
    }

    fn login_view(&self) -> Element<'_, Msg> {
        let intro = column![
            text("3. The download account").font(style::BARLOW).size(20),
            text("TopFrag Stats logs in to Steam to fetch the demos from Valve. With a secondary Steam account used only by TopFrag Stats, downloads never wait. With your own, they wait until CS2 is closed, since Steam allows one game session per account; but TopFrag Stats also reads your old matches from Steam by itself, with their scoreboards. Steam shows those only to their owner.")
                .size(13)
                .color(style::MUTED),
        ]
        .spacing(6);
        let state: Element<'_, Msg> = match &self.login {
            Login::Idle => button(text("Log in with a QR code"))
                .on_press(Msg::StartLogin)
                .padding([10, 18])
                .style(style::primary)
                .into(),
            Login::Starting => text("Starting the login…").color(style::SOFT).into(),
            Login::Qr(data) => row![
                container(qr_code(data).cell_size(4)).padding(8).style(|_| container::Style::default().background(iced::Color::WHITE)),
                text("Scan this code with the Steam mobile app, signed in to the download account. No password is typed here.").width(Length::Fill),
            ]
            .spacing(16)
            .align_y(Alignment::Center)
            .into(),
            Login::Approve => text("Approve the login in the Steam mobile app.").color(style::SOFT).into(),
            Login::Done { account, is_linked } => {
                let mut c = column![crate::icons::before(crate::icons::Icon::Check, format!("Logged in as {account}"), 16.0, style::WIN_GREEN)].spacing(4);
                if *is_linked {
                    c = c.push(text("Your old matches are being read from Steam in the background. The first time takes about half an hour.").size(13).color(style::MUTED));
                    c = c.push(text("This is a linked account, so downloads wait while you play CS2 on it.").size(13).color(style::T_GOLD));
                }
                c.into()
            }
            Login::Failed(why) => column![
                text(why).color(style::LOSS_RED),
                button(text("Try again")).on_press(Msg::StartLogin).padding([10, 18]).style(style::secondary),
            ]
            .spacing(8)
            .into(),
        };
        let mut col = column![intro, state].spacing(12);
        if matches!(self.login, Login::Idle | Login::Failed(_)) {
            col = col.push(
                text("You can also do this later: until then, new matches are found but wait for a download account.")
                    .size(13)
                    .color(style::MUTED),
            );
        }
        container(col).padding(14).width(Length::Fill).style(style::card).into()
    }
}

/// Whether the download account is a linked one (downloads then wait while CS2 runs).
fn login_status() -> Task<Msg> {
    Task::perform(
        async {
            let r = client::steam().get_game_coordinator_login(pb::GetGameCoordinatorLoginRequest {}).await?;
            Ok(r.into_inner())
        },
        Msg::LoginStatus,
    )
}

/// The QR login's events, as they arrive.
pub fn login_stream() -> impl iced::futures::Stream<Item = client::Result<LoginEvent>> {
    iced::stream::channel(8, async |mut out: iced::futures::channel::mpsc::Sender<client::Result<LoginEvent>>| {
        let req = pb::StartGameCoordinatorLoginRequest {
            method: Some(pb::start_game_coordinator_login_request::Method::Qr(pb::QrLogin {})),
        };
        let mut stream = match client::steam().start_game_coordinator_login(req).await {
            Ok(r) => r.into_inner(),
            Err(e) => {
                let _ = out.send(Err(e.into())).await;
                return;
            }
        };
        while let Some(item) = stream.next().await {
            let ev = match item {
                Ok(m) => match m.event {
                    Some(ev) => Ok(ev),
                    None => continue,
                },
                Err(e) => Err(e.into()),
            };
            let stop = matches!(ev, Ok(LoginEvent::LoggedInAccount(_)) | Ok(LoginEvent::Failed(_)) | Err(_));
            if out.send(ev).await.is_err() || stop {
                return;
            }
        }
    })
}

pub fn link_error(e: &client::Error) -> String {
    match (e.code, e.reason) {
        (_, pb::ErrorReason::AuthCodeInvalid) => "Steam didn't accept this game authentication code for this account. Check the account and the code.".into(),
        (_, pb::ErrorReason::ApiKeyMissing | pb::ErrorReason::ApiKeyInvalid) => "Downloads need a working Steam API key: go back a step to add one.".into(),
        (_, pb::ErrorReason::OfflineMode) => "Offline mode is on, so downloads can't be set up.".into(),
        (tonic::Code::InvalidArgument, _) if e.message.contains("this account's") => "This share code isn't from one of this account's matches.".into(),
        (tonic::Code::InvalidArgument, _) if e.message.contains("share code") => "A share code looks like CSGO-xxxxx-xxxxx-xxxxx-xxxxx-xxxxx.".into(),
        _ if e.unreachable() => "Can't reach TopFrag Stats' background service.".into(),
        _ => "Couldn't link the account. Try again.".into(),
    }
}

pub fn login_error(e: &client::Error) -> String {
    match e.reason {
        pb::ErrorReason::OfflineMode => "Offline mode is on, so TopFrag Stats can't log in to Steam.".into(),
        pb::ErrorReason::SteamUnreachable => "Steam can't be reached right now. Try again in a moment.".into(),
        _ if e.unreachable() => "Can't reach TopFrag Stats' background service.".into(),
        _ => "The login didn't work. Try again.".into(),
    }
}
