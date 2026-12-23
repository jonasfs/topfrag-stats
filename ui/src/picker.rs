//! Picking a player from the ones found in the demos: "Who are you?" and the account to
//! download for. Most matches first, searchable by any name, SteamID or profile link.

use iced::widget::{button, column, container, row, scrollable, text, text_input};
use iced::{Alignment, Element, Length, Task};

use crate::client;
use crate::rpc::pb;
use crate::style;

/// How many players the list shows; searching finds the rest.
const SHOWN: i32 = 30;

#[derive(Debug, Clone)]
pub enum Msg {
    Query(String),
    Loaded(String, client::Result<Vec<pb::PlayerSummary>>),
    Select(pb::PlayerSummary),
    Refresh,
    Redraw,
}

pub struct Picker {
    query: String,
    players: Vec<pb::PlayerSummary>,
    selected: Option<pb::PlayerSummary>,
    /// The user clicked someone: the pre-selection stops following the list.
    picked: bool,
    /// Pre-select this player when they're listed (e.g. the linked account).
    preferred: Option<u64>,
    loaded: bool,
    error: Option<String>,
}

impl Picker {
    pub fn new(preferred: Option<u64>) -> (Self, Task<Msg>) {
        let p = Picker {
            query: String::new(),
            players: Vec::new(),
            selected: None,
            picked: false,
            preferred: preferred.filter(|&id| id != 0),
            loaded: false,
            error: None,
        };
        let task = p.load();
        (p, task)
    }

    pub fn selected(&self) -> Option<&pb::PlayerSummary> {
        self.selected.as_ref()
    }

    fn load(&self) -> Task<Msg> {
        let query = self.query.trim().to_string();
        let order = if query.is_empty() {
            pb::search_players_request::Order::MatchCount
        } else {
            pb::search_players_request::Order::Unspecified
        };
        Task::perform(
            {
                let query = query.clone();
                async move {
                    let res = client::players()
                        .search_players(pb::SearchPlayersRequest {
                            query,
                            page_size: SHOWN,
                            order: order as i32,
                            ..Default::default()
                        })
                        .await?;
                    Ok(res.into_inner().players)
                }
            },
            move |r| Msg::Loaded(query.clone(), r),
        )
    }

    pub fn update(&mut self, msg: Msg) -> Task<Msg> {
        match msg {
            Msg::Query(q) => {
                self.query = q;
                self.load()
            }
            Msg::Refresh => self.load(),
            Msg::Loaded(query, result) => {
                if query != self.query.trim() {
                    return Task::none(); // an answer to an older search
                }
                match result {
                    Ok(players) => {
                        let ids: Vec<u64> = players.iter().filter(|p| !p.avatar_url.is_empty()).map(|p| p.steam_id).collect();
                        self.players = players;
                        self.loaded = true;
                        self.error = None;
                        if !self.picked && query.is_empty() {
                            // Follow the list until the user picks: the top player, or the
                            // preferred one once the scan has found them.
                            let preferred = self
                                .preferred
                                .and_then(|id| self.players.iter().find(|p| p.steam_id == id));
                            self.selected = preferred.or(self.players.first()).cloned();
                        }
                        crate::avatars::fetch(ids, Msg::Redraw)
                    }
                    Err(e) => {
                        self.error = Some(describe(&e));
                        Task::none()
                    }
                }
            }
            Msg::Redraw => Task::none(),
            Msg::Select(p) => {
                self.selected = Some(p);
                self.picked = true;
                Task::none()
            }
        }
    }

    pub fn view(&self) -> Element<'_, Msg> {
        let search = text_input("Search by name, SteamID or profile link", &self.query).style(style::input)
            .on_input(Msg::Query)
            .padding(10);

        let list: Element<'_, Msg> = if !self.loaded && self.error.is_none() {
            text("Loading players…").color(style::MUTED).into()
        } else if self.players.is_empty() {
            let msg = if self.query.trim().is_empty() {
                "No players yet. They appear here as your demos are read."
            } else {
                "No player found. Try another name, a SteamID64 or a steamcommunity.com/profiles/… link."
            };
            text(msg).color(style::MUTED).into()
        } else {
            let selected = self.selected.as_ref().map(|p| p.steam_id);
            let rows = self.players.iter().map(|p| player_row(p, selected == Some(p.steam_id)));
            scrollable(column(rows).spacing(6).padding(iced::Padding::ZERO.right(12))).direction(style::thin()).style(style::scroll)
                .height(Length::Fill)
                .into()
        };

        let mut col = column![search].spacing(12);
        if let Some(e) = &self.error {
            col = col.push(text(e).color(style::LOSS_RED));
        }
        col.push(list).height(Length::Fill).into()
    }
}

fn player_row(p: &pb::PlayerSummary, selected: bool) -> Element<'_, Msg> {
    let avatar = crate::avatars::view(p.steam_id, 36.0);
    let mut first = row![text(&p.current_name).size(16)].spacing(8).align_y(iced::Alignment::Center);
    if p.banned {
        first = first.push(style::ban_badge(p.vac_banned));
    }
    let mut name = column![first];
    if !p.matched_name.is_empty() {
        name = name.push(text(format!("played as {}", p.matched_name)).size(12).color(style::MUTED));
    }
    let matches = match p.match_count {
        1 => "1 match".to_string(),
        n => format!("{n} matches"),
    };
    let marker = container(container(iced::widget::Space::new().width(8).height(8)).style(move |_| container::Style {
        background: selected.then_some(style::ACCENT.into()),
        border: iced::Border { radius: 4.0.into(), ..Default::default() },
        ..Default::default()
    }))
    .center(16)
    .style(move |_| container::Style {
        border: iced::Border { color: if selected { style::ACCENT } else { style::MUTED }, width: 1.5, radius: 8.0.into() },
        ..Default::default()
    });
    button(
        row![
            marker,
            avatar,
            container(name).width(Length::Fill),
            text(matches).color(style::MUTED)
        ]
        .spacing(14)
        .align_y(Alignment::Center),
    )
    .on_press(Msg::Select(p.clone()))
    .padding([8, 12])
    .width(Length::Fill)
    .style(style::choice(selected))
    .into()
}

fn describe(e: &client::Error) -> String {
    if e.unreachable() {
        "Can't reach TopFrag Stats' background service.".into()
    } else if e.code == tonic::Code::FailedPrecondition {
        "Custom profile links (steamcommunity.com/id/…) need a Steam API key. Use the profile's number or a /profiles/ link.".into()
    } else {
        "Couldn't search players.".into()
    }
}
