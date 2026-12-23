//! "Who are you?" The players found in the demos, most matches first, the top one
//! (or a restored backup's) pre-selected. It fills while the quick scan reads the demos.

use iced::widget::{column, container, text};
use iced::{Element, Length, Task};

use super::folders::update_settings;
use super::{Done, Progress, footer, frame};
use crate::client;
use crate::picker::{self, Picker};
use crate::rpc::pb;
use crate::style;

#[derive(Debug, Clone)]
pub enum Msg {
    Picker(picker::Msg),
    Confirm,
    Saved(client::Result<u64>),
    Back,
}

pub struct WhoAmI {
    picker: Picker,
    saving: bool,
    error: Option<String>,
}

impl WhoAmI {
    pub fn new(preferred: Option<u64>) -> (Self, Task<Msg>) {
        let (picker, task) = Picker::new(preferred);
        (WhoAmI { picker, saving: false, error: None }, task.map(Msg::Picker))
    }

    pub fn refresh(&mut self) -> Task<Msg> {
        self.picker.update(picker::Msg::Refresh).map(Msg::Picker)
    }

    pub fn update(&mut self, msg: Msg) -> (Task<Msg>, Option<Done>) {
        match msg {
            Msg::Picker(m) => return (self.picker.update(m).map(Msg::Picker), None),
            Msg::Confirm => {
                let Some(p) = self.picker.selected() else { return (Task::none(), None) };
                let id = p.steam_id;
                self.saving = true;
                self.error = None;
                return (
                    Task::perform(
                        async move {
                            update_settings(pb::Settings { viewing_as_steam_id: id, ..Default::default() }, "viewing_as_steam_id")
                                .await?;
                            Ok(id)
                        },
                        Msg::Saved,
                    ),
                    None,
                );
            }
            Msg::Saved(Ok(id)) => return (Task::none(), Some(Done::Me(id))),
            Msg::Saved(Err(_)) => {
                self.saving = false;
                self.error = Some("Couldn't save your choice. Try again.".into());
            }
            Msg::Back => return (Task::none(), Some(Done::Back)),
        }
        (Task::none(), None)
    }

    pub fn view(&self, progress: &Progress) -> Element<'_, Msg> {
        let mut body = column![container(self.picker.view().map(Msg::Picker)).height(Length::Fill)].spacing(12);
        if let Some(line) = progress.line() {
            body = body.push(text(line).size(13).color(style::MUTED));
        }
        if let Some(e) = &self.error {
            body = body.push(text(e).color(style::LOSS_RED));
        }
        let ok = !self.saving && self.picker.selected().is_some();
        frame(
            2,
            "Who are you?",
            "Pick yourself from the players in your demos, so your stats are shown from your side. This isn't a login: nothing is sent to Steam, and you can change it in Settings.",
            body.height(Length::Fill).into(),
            footer(Some(Msg::Back), "That's me", ok.then_some(Msg::Confirm)),
        )
    }
}
