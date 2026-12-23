//! The first screen: what the app does, and what it does with the user's data. A backup can be
//! restored from here.

use std::path::PathBuf;
use std::time::Duration;

use iced::widget::{button, column, container, row, scrollable, space, text};
use iced::{Element, Length, Task};

use super::{Done, frame, footer};
use crate::client;
use crate::icons::{self, Icon};
use crate::rpc::pb;
use crate::style;

const CODE_PAGE: &str = "https://github.com/jonasfs/topfrag-stats";

#[derive(Debug, Clone)]
pub enum Msg {
    FirstTime,
    Code,
    WantRestore,
    Backups(client::Result<Vec<pb::Backup>>),
    Choose(Source),
    PickFile,
    Picked(Option<PathBuf>),
    Restore,
    Restored(client::Result<()>),
    Back,
    Up(bool),
}

#[derive(Debug, Clone, PartialEq)]
pub enum Source {
    Backup(String),
    File(PathBuf),
}

enum Mode {
    Ask,
    Choose,
    Restoring,
}

pub struct Welcome {
    mode: Mode,
    backups: Option<Vec<pb::Backup>>,
    file: Option<PathBuf>,
    source: Option<Source>,
    error: Option<String>,
}

impl Welcome {
    pub fn new() -> Self {
        Welcome { mode: Mode::Ask, backups: None, file: None, source: None, error: None }
    }

    pub fn update(&mut self, msg: Msg) -> (Task<Msg>, Option<Done>) {
        match msg {
            Msg::FirstTime => return (Task::none(), Some(Done::Next)),
            Msg::Code => {
                let _ = open::that_detached(CODE_PAGE);
            }
            Msg::WantRestore => {
                self.mode = Mode::Choose;
                self.error = None;
                return (
                    Task::perform(
                        async {
                            let r = client::system().list_backups(pb::ListBackupsRequest {}).await?;
                            Ok(r.into_inner().backups)
                        },
                        Msg::Backups,
                    ),
                    None,
                );
            }
            Msg::Backups(r) => match r {
                Ok(b) => {
                    if self.source.is_none() {
                        self.source = b.first().map(|b| Source::Backup(b.id.clone()));
                    }
                    self.backups = Some(b);
                }
                Err(_) => self.backups = Some(Vec::new()),
            },
            Msg::Choose(s) => self.source = Some(s),
            Msg::PickFile => {
                return (
                    Task::perform(
                        async {
                            rfd::AsyncFileDialog::new()
                                .set_title("Choose a TopFrag Stats backup")
                                .add_filter("TopFrag Stats backup", &["db"])
                                .pick_file()
                                .await
                                .map(|f| f.path().to_path_buf())
                        },
                        Msg::Picked,
                    ),
                    None,
                );
            }
            Msg::Picked(p) => {
                if let Some(p) = p {
                    self.file = Some(p.clone());
                    self.source = Some(Source::File(p));
                }
            }
            Msg::Restore => {
                let Some(source) = self.source.clone() else { return (Task::none(), None) };
                self.mode = Mode::Restoring;
                self.error = None;
                let req = pb::RestoreBackupRequest {
                    source: Some(match source {
                        Source::Backup(id) => pb::restore_backup_request::Source::BackupId(id),
                        Source::File(p) => pb::restore_backup_request::Source::Path(p.display().to_string()),
                    }),
                };
                return (
                    Task::perform(
                        async move {
                            client::system().restore_backup(req).await?;
                            Ok(())
                        },
                        Msg::Restored,
                    ),
                    None,
                );
            }
            Msg::Restored(Err(e)) => {
                self.mode = Mode::Choose;
                self.error = Some(restore_error(&e));
            }
            // The daemon restarts with the restored data: wait until it answers again.
            Msg::Restored(Ok(())) => return (wait_until_up(), None),
            Msg::Up(false) => return (wait_until_up(), None),
            Msg::Up(true) => return (Task::none(), Some(Done::Restored)),
            Msg::Back => {
                self.mode = Mode::Ask;
                self.error = None;
            }
        }
        (Task::none(), None)
    }

    pub fn view(&self) -> Element<'_, Msg> {
        match self.mode {
            Mode::Ask => welcome(),
            Mode::Choose | Mode::Restoring => self.choose_view(),
        }
    }

    fn choose_view(&self) -> Element<'_, Msg> {
        let restoring = matches!(self.mode, Mode::Restoring);
        let mut list = column![].spacing(6);
        match &self.backups {
            None => list = list.push(text("Looking for backups…").color(style::MUTED)),
            Some(b) if b.is_empty() => {
                list = list.push(
                    text("No backups in TopFrag Stats' backup folder on this PC. Choose a backup file, e.g. from another drive or the old PC.")
                        .color(style::MUTED),
                )
            }
            Some(b) => {
                for backup in b {
                    let source = Source::Backup(backup.id.clone());
                    let when = backup
                        .created_at
                        .as_ref()
                        .map(|t| format_utc(t.seconds))
                        .unwrap_or_default();
                    list = list.push(choice(
                        format!("Backup from {when}"),
                        format!("{} · TopFrag Stats {}", size(backup.size_bytes), backup.app_version),
                        self.source.as_ref() == Some(&source),
                        Msg::Choose(source),
                    ));
                }
            }
        }
        if let Some(f) = &self.file {
            let source = Source::File(f.clone());
            list = list.push(choice(
                f.file_name().map(|n| n.to_string_lossy().into_owned()).unwrap_or_default(),
                f.display().to_string(),
                self.source.as_ref() == Some(&source),
                Msg::Choose(source),
            ));
        }
        let mut body = column![
            scrollable(list).direction(style::thin()).style(style::scroll).height(Length::Shrink),
            button(text("Choose a backup file…")).on_press_maybe((!restoring).then_some(Msg::PickFile)).padding(0).style(style::link),
            text("Your current data is backed up first, so restoring never loses anything. After restoring, you'll add your demo folders and enter your Steam keys again: they aren't in backups.")
                .size(13)
                .color(style::MUTED),
        ]
        .spacing(14);
        if let Some(e) = &self.error {
            body = body.push(text(e).color(style::LOSS_RED));
        }
        if restoring {
            body = body.push(text("Restoring… TopFrag Stats restarts with your data in a moment.").color(style::SOFT));
        }
        frame(
            0,
            "Restore your data",
            "Pick the backup to restore.",
            body.into(),
            footer(
                (!restoring).then_some(Msg::Back),
                "Restore",
                (!restoring && self.source.is_some()).then_some(Msg::Restore),
            ),
        )
    }
}

fn welcome<'a>() -> Element<'a, Msg> {
    let fact = |title: &'a str, about: &'a str| {
        row![
            icons::icon(Icon::Shield, 20.0, style::WIN_GREEN),
            column![text(title).size(16), text(about).size(14).color(style::MUTED)].spacing(3).width(Length::Fill),
        ]
        .spacing(14)
    };
    let safe = column![
        text("Before you start: is it safe?").font(style::BARLOW).size(22),
        fact(
            "It doesn't need your Steam account",
            "So it can't touch your skins either. The setup is two steps, both about files on this PC: where your demos are, and which player is you. Connecting Steam is an optional extra at the end, and it says exactly what it's for.",
        ),
        fact(
            "Your stats stay on this PC",
            "There's no TopFrag server and no account to create. By itself, the app only goes online to look for new versions on GitHub.",
        ),
        fact("It isn't a cheat", "It reads recorded demos. It never reads or changes the running game's memory."),
        row![
            icons::icon(Icon::Shield, 20.0, style::WIN_GREEN),
            column![
                text("Anyone can check").size(16),
                row![
                    text("TopFrag Stats is open source: all of its code is public.").size(14).color(style::MUTED),
                    button(icons::after("See the code", Icon::External, 14.0, style::SOFT)).on_press(Msg::Code).padding(0).style(style::link),
                ]
                .spacing(10)
                .align_y(iced::Alignment::Center),
            ]
            .spacing(3),
        ]
        .spacing(14),
    ]
    .spacing(18);
    frame(
        0,
        "Welcome to TopFrag Stats",
        "It reads your CS2 and CS:GO demos and shows how you play: your matches, maps, weapons, utility, duels and rating over time.",
        super::scrolled(container(safe).padding(20).width(Length::Fill).style(style::card).into()),
        row![
            button(text("Restore a backup")).on_press(Msg::WantRestore).padding([10, 18]).style(style::secondary),
            space::horizontal().width(Length::Fill),
            button(text("Get started")).on_press(Msg::FirstTime).padding([10, 18]).style(style::primary),
        ]
        .into(),
    )
}

fn choice<'a>(title: String, detail: String, selected: bool, msg: Msg) -> Element<'a, Msg> {
    button(column![text(title), text(detail).size(12).color(style::MUTED)].spacing(2))
        .on_press(msg)
        .padding([8, 12])
        .width(Length::Fill)
        .style(style::choice(selected))
        .into()
}

pub fn restore_error(e: &client::Error) -> String {
    match e.code {
        tonic::Code::FailedPrecondition => "This backup is from a newer version of TopFrag Stats. Update TopFrag Stats, then restore it.".into(),
        tonic::Code::InvalidArgument => "That file isn't a TopFrag Stats backup.".into(),
        tonic::Code::NotFound => "The backup file isn't there anymore.".into(),
        _ if e.unreachable() => "Can't reach TopFrag Stats' background service.".into(),
        _ => "Restoring failed. Your data is unchanged.".into(),
    }
}

/// Asks the daemon for its status after a short wait: true once it answers.
fn wait_until_up() -> Task<Msg> {
    Task::perform(
        async {
            tokio::time::sleep(Duration::from_millis(500)).await;
            client::system().get_status(pb::GetStatusRequest {}).await.is_ok()
        },
        Msg::Up,
    )
}

pub fn size(bytes: i64) -> String {
    let b = bytes as f64;
    if b >= 1e9 {
        format!("{:.1} GB", b / 1e9)
    } else if b >= 1e6 {
        format!("{:.0} MB", b / 1e6)
    } else {
        format!("{:.0} KB", b / 1e3)
    }
}

/// A UTC timestamp as "2026-11-16 14:05 UTC", without a time zone library.
pub fn format_utc(secs: i64) -> String {
    let days = secs.div_euclid(86_400);
    let rem = secs.rem_euclid(86_400);
    // Civil from days (Howard Hinnant's algorithm).
    let z = days + 719_468;
    let era = z.div_euclid(146_097);
    let doe = z - era * 146_097;
    let yoe = (doe - doe / 1460 + doe / 36_524 - doe / 146_096) / 365;
    let doy = doe - (365 * yoe + yoe / 4 - yoe / 100);
    let mp = (5 * doy + 2) / 153;
    let d = doy - (153 * mp + 2) / 5 + 1;
    let m = if mp < 10 { mp + 3 } else { mp - 9 };
    let y = yoe + era * 400 + i64::from(m <= 2);
    format!("{y}-{m:02}-{d:02} {:02}:{:02} UTC", rem / 3600, rem % 3600 / 60)
}

#[cfg(test)]
mod tests {
    #[test]
    fn format_utc() {
        assert_eq!(super::format_utc(0), "1970-01-01 00:00 UTC");
        assert_eq!(super::format_utc(1_794_837_900), "2026-11-16 14:05 UTC");
    }
}
