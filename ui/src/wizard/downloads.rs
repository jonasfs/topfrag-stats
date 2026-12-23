//! Automatic downloads, one of the extras, in two screens: the two codes that find the player's
//! matches, then the Steam login by QR code that fetches their demos.

use iced::futures::{SinkExt, StreamExt};
use iced::task;
use iced::widget::{button, column, container, qr_code, row, space, text, text_input};
use iced::{Alignment, Element, Length, Task};

use super::{Done, explain, frame, open_page, scrolled};
use crate::client;
use crate::icons::{self, Icon};
use crate::rpc::pb;
use crate::style;

use pb::start_game_coordinator_login_response::Event as LoginEvent;

const CODES_PAGE: &str = "https://help.steampowered.com/en/wizard/HelpWithGameIssue/?appid=730&issueid=128";

#[derive(Debug, Clone)]
pub enum Msg {
    Existing(client::Result<(String, Vec<pb::LinkedAccount>, pb::GetGameCoordinatorLoginResponse)>),
    Redraw,
    AuthCode(String),
    ShareCode(String),
    GetCodes,
    Link,
    Linked(client::Result<pb::LinkedAccount>),
    StartLogin,
    Login(client::Result<LoginEvent>),
    LoginEnded,
    LoginStatus(client::Result<pb::GetGameCoordinatorLoginResponse>),
    Continue,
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
    /// Whose matches: the player from "Who are you?".
    me: u64,
    name: String,
    auth_code: String,
    share_code: String,
    linking: bool,
    linked: Option<pb::LinkedAccount>,
    login: Login,
    login_task: Option<task::Handle>,
    error: Option<String>,
}

impl Downloads {
    pub fn new(me: u64) -> (Self, Task<Msg>) {
        let mut d = Downloads {
            me,
            name: me.to_string(),
            auth_code: String::new(),
            share_code: String::new(),
            linking: false,
            linked: None,
            login: Login::Idle,
            login_task: None,
            error: None,
        };
        // Development only: the second screen, before the login, with a code that logs nobody in, or
        // logged in (TFPARSER_UI_LOGIN=idle, qr or done).
        if cfg!(debug_assertions)
            && let Ok(state) = std::env::var("TFPARSER_UI_LOGIN")
        {
            d.linked = Some(pb::LinkedAccount { steam_id: me, ..Default::default() });
            d.login = match state.as_str() {
                "qr" => qr_code::Data::new("https://example.com/not-a-login").map_or(Login::Idle, Login::Qr),
                "done" => Login::Done { account: "example".into(), is_linked: true },
                _ => Login::Idle,
            };
        }
        let existing = Task::perform(
            async move {
                let req = pb::SearchPlayersRequest { query: me.to_string(), page_size: 1, ..Default::default() };
                let found = client::players().search_players(req).await?.into_inner().players;
                let name = found.into_iter().next().map(|p| p.current_name).unwrap_or_default();
                let accounts = client::steam().list_linked_accounts(pb::ListLinkedAccountsRequest {}).await?.into_inner().accounts;
                let login = client::steam().get_game_coordinator_login(pb::GetGameCoordinatorLoginRequest {}).await?.into_inner();
                Ok((name, accounts, login))
            },
            Msg::Existing,
        );
        (d, Task::batch([existing, crate::avatars::fetch(vec![me], Msg::Redraw)]))
    }

    pub fn update(&mut self, msg: Msg) -> (Task<Msg>, Option<Done>) {
        match msg {
            Msg::Redraw => {}
            Msg::Existing(Ok((name, accounts, login))) => {
                if !name.is_empty() {
                    self.name = name;
                }
                if self.linked.is_none() {
                    let me = self.me;
                    self.linked = accounts.into_iter().find(|a| a.steam_id == me);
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
                let req = pb::LinkAccountRequest {
                    steam_id: self.me,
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
            Msg::Back => return (Task::none(), Some(Done::Back)),
        }
        (Task::none(), None)
    }

    pub fn view(&self) -> Element<'_, Msg> {
        match &self.linked {
            None => self.codes_view(),
            Some(a) => self.login_view(a),
        }
    }

    /// The first screen: whose matches, and the two codes that find them.
    fn codes_view(&self) -> Element<'_, Msg> {
        let who = row![
            crate::avatars::view(self.me, 36.0),
            column![text(self.name.as_str()).size(16), text("The account whose matches are downloaded.").size(13).color(style::MUTED)].spacing(2),
        ]
        .spacing(12)
        .align_y(Alignment::Center);
        let mut form = column![
            text("How to get them").font(style::BARLOW).size(20),
            row![
                text("1. Open Steam's page, logged in as this account.").size(15),
                open_page("Open the page", Msg::GetCodes),
            ]
            .spacing(10)
            .align_y(Alignment::Center),
            text("2. Create an authentication code there, and paste it here.").size(15),
            text_input("Game authentication code (AAAA-AAAAA-AAAA)", &self.auth_code).style(style::input)
                .on_input(Msg::AuthCode)
                .secure(true)
                .padding(10),
            text("3. Copy the share code of your most recent match from the same page.").size(15),
            text_input("Most recent share code (CSGO-xxxxx-xxxxx-xxxxx-xxxxx-xxxxx)", &self.share_code).style(style::input)
                .on_input(Msg::ShareCode)
                .on_submit(Msg::Link)
                .padding(10),
        ]
        .spacing(10);
        if let Some(e) = &self.error {
            form = form.push(text(e).color(style::LOSS_RED));
        }
        let used: &[&str] = &[
            "The authentication code lets the app ask Steam which matches this account played.",
            "The share code says which match to start from.",
        ];
        let safe: &[&str] = &[
            "The code only opens your CS2 match list. It can't log in, and it doesn't reach your skins or friends.",
            super::kept(),
            "You can cancel the code on the same Steam page at any time.",
        ];
        let can_link = !self.linking && !self.auth_code.trim().is_empty() && !self.share_code.trim().is_empty();
        frame(
            3,
            "Automatic downloads: find your matches",
            "Step 1 of 2. Two codes tell TopFrag Stats when this account has played a new match.",
            scrolled(column![container(who).padding(14).width(Length::Fill).style(style::card), form, explain(used, "", safe)].spacing(20).into()),
            super::footer(Some(Msg::Back), if self.linking { "Checking with Steam…" } else { "Continue" }, can_link.then_some(Msg::Link)),
        )
    }

    /// The second screen: the login that fetches the demos.
    fn login_view<'a>(&'a self, a: &'a pb::LinkedAccount) -> Element<'a, Msg> {
        let mut body = column![].spacing(18);
        if a.download_status() == pb::linked_account::DownloadStatus::SteamUnreachable {
            body = body.push(text("Your codes are saved. Steam couldn't be reached to check them; TopFrag Stats checks them later.").size(14).color(style::T_GOLD));
        }
        let state: Element<'_, Msg> = match &self.login {
            Login::Idle => column![
                text("You log in by scanning a QR code with the Steam app on your phone.").size(15),
                button(text("Show the QR code")).on_press(Msg::StartLogin).padding([10, 18]).style(style::primary),
            ]
            .spacing(14)
            .into(),
            Login::Starting => text("Getting a QR code from Steam…").color(style::SOFT).into(),
            Login::Qr(data) => row![
                super::qr(data),
                column![
                    text("Scan this with the Steam app on your phone").size(17),
                    text("Open the Steam app, tap Steam Guard, then scan the code and approve the login.")
                        .size(14)
                        .color(style::MUTED),
                ]
                .spacing(6)
                .width(Length::Fill),
            ]
            .spacing(20)
            .align_y(Alignment::Center)
            .into(),
            Login::Approve => text("Approve the login in the Steam app on your phone.").color(style::SOFT).into(),
            Login::Done { account, is_linked } => {
                let mut c = column![icons::before(Icon::Check, format!("Logged in as {account}"), 16.0, style::WIN_GREEN)].spacing(6);
                c = c.push(if *is_linked {
                    text("Your old matches are being read from Steam in the background: about half an hour the first time. New demos download when CS2 is closed.").size(14).color(style::MUTED)
                } else {
                    text("New matches download a few minutes after they end.").size(14).color(style::MUTED)
                });
                c.into()
            }
            Login::Failed(why) => column![
                text(why).color(style::LOSS_RED),
                button(text("Try again")).on_press(Msg::StartLogin).padding([10, 18]).style(style::secondary),
            ]
            .spacing(8)
            .into(),
        };
        let used: &[&str] = &[
            "Getting the download links of your new demos from CS2's servers. Downloads wait until you close CS2.",
            "Reading your CS2 match history on Steam, so your old matches show up too, with their scoreboards.",
            "Nothing else: the app has no code for trades, your skins, the market or your wallet.",
        ];
        let care = "It's a full login, like signing in to Steam on another PC. If that's more trust than you want to give, skip it: everything else works without it.";
        let safe: &[&str] = &[
            "You never type your password. With Steam Guard on your phone, Steam also asks you there before skins are traded or sold.",
            super::kept(),
            "Log out in Settings any time. You can also end it from Steam, under Authorized Devices.",
        ];
        body = body.push(state).push(explain(used, care, safe));
        let done = matches!(self.login, Login::Done { .. });
        let next = button(text(if done { "Continue" } else { "Skip for now" }))
            .on_press(Msg::Continue)
            .padding([10, 18])
            .style(if done { style::primary } else { style::secondary });
        frame(
            3,
            "Automatic downloads: fetch the demos",
            "Step 2 of 2. Valve gives demo links only to people logged in to Steam, so this step needs a login.",
            scrolled(body.into()),
            row![button(text("Back")).on_press(Msg::Back).padding([10, 18]).style(style::secondary), space::horizontal().width(Length::Fill), next].into(),
        )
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
