//! A floating menu under a button: any content, on top of the page, so nothing below moves.
//! iced's own pick_list only holds a plain list of single choices.
//!
//! The app keeps which menu is open; the button's own message toggles it. The menu asks to close
//! (`on_dismiss`) on Esc and on a click outside. That click does nothing else, so closing a menu
//! never opens a match by accident, unless it lands on another dropdown's button, which opens.

use std::cell::RefCell;
use std::time::{Duration, Instant};

use iced::advanced::widget::{Operation, Tree};
use iced::advanced::{Clipboard, Layout, Shell, Widget, layout, mouse, overlay, renderer};
use iced::keyboard::{self, key};
use iced::{Element, Event, Length, Point, Rectangle, Size, Theme, Vector};

/// Between the button and the menu.
const GAP: f32 = 6.0;
/// The menu stays this far from the window's edges.
const EDGE: f32 = 8.0;
/// Room around the menu for its shadow: iced clips an overlay to its bounds.
const SHADOW: f32 = 28.0;

thread_local! {
    /// Where the dropdown buttons are, noted each time iced asks for the overlays, which it does
    /// just before handing them the events.
    static BUTTONS: RefCell<Vec<(Rectangle, Instant)>> = const { RefCell::new(Vec::new()) };
}

pub struct Dropdown<'a, Message, Renderer = iced::Renderer> {
    button: Element<'a, Message, Theme, Renderer>,
    menu: Option<Element<'a, Message, Theme, Renderer>>,
    on_dismiss: Message,
    on_press: Option<Message>,
}

impl<Message, Renderer> Dropdown<'_, Message, Renderer> {
    /// Sent when the button is pressed with the menu closed, for one that takes no messages of its
    /// own: a text field, whose menu opens again when clicked.
    pub fn on_press(mut self, message: Message) -> Self {
        self.on_press = Some(message);
        self
    }
}

/// `button`, with `menu` floating under it while there is one.
pub fn dropdown<'a, Message, Renderer>(
    button: impl Into<Element<'a, Message, Theme, Renderer>>,
    menu: Option<Element<'a, Message, Theme, Renderer>>,
    on_dismiss: Message,
) -> Dropdown<'a, Message, Renderer>
where
    Message: Clone + 'a,
    Renderer: iced::advanced::text::Renderer + 'a,
{
    // Taller than the window: it scrolls.
    let menu = menu.map(|m| iced::widget::container(iced::widget::scrollable(m).direction(crate::style::thin()).style(crate::style::scroll)).style(crate::style::menu).into());
    Dropdown { button: button.into(), menu, on_dismiss, on_press: None }
}

impl<Message: Clone, Renderer: renderer::Renderer> Widget<Message, Theme, Renderer> for Dropdown<'_, Message, Renderer> {
    fn children(&self) -> Vec<Tree> {
        std::iter::once(&self.button).chain(&self.menu).map(Tree::new).collect()
    }

    fn diff(&self, tree: &mut Tree) {
        tree.diff_children(&std::iter::once(&self.button).chain(&self.menu).map(|e| e.as_widget()).collect::<Vec<_>>());
    }

    fn size(&self) -> Size<Length> {
        self.button.as_widget().size()
    }

    fn size_hint(&self) -> Size<Length> {
        self.button.as_widget().size_hint()
    }

    fn layout(&mut self, tree: &mut Tree, renderer: &Renderer, limits: &layout::Limits) -> layout::Node {
        self.button.as_widget_mut().layout(&mut tree.children[0], renderer, limits)
    }

    fn operate(&mut self, tree: &mut Tree, layout: Layout<'_>, renderer: &Renderer, operation: &mut dyn Operation) {
        self.button.as_widget_mut().operate(&mut tree.children[0], layout, renderer, operation);
    }

    fn update(
        &mut self,
        tree: &mut Tree,
        event: &Event,
        layout: Layout<'_>,
        cursor: mouse::Cursor,
        renderer: &Renderer,
        clipboard: &mut dyn Clipboard,
        shell: &mut Shell<'_, Message>,
        viewport: &Rectangle,
    ) {
        if let (Event::Mouse(mouse::Event::ButtonPressed(mouse::Button::Left)), None, Some(m)) = (event, &self.menu, &self.on_press) {
            if cursor.is_over(layout.bounds()) {
                shell.publish(m.clone());
            }
        }
        self.button.as_widget_mut().update(&mut tree.children[0], event, layout, cursor, renderer, clipboard, shell, viewport);
    }

    fn mouse_interaction(&self, tree: &Tree, layout: Layout<'_>, cursor: mouse::Cursor, viewport: &Rectangle, renderer: &Renderer) -> mouse::Interaction {
        self.button.as_widget().mouse_interaction(&tree.children[0], layout, cursor, viewport, renderer)
    }

    fn draw(
        &self,
        tree: &Tree,
        renderer: &mut Renderer,
        theme: &Theme,
        style: &renderer::Style,
        layout: Layout<'_>,
        cursor: mouse::Cursor,
        viewport: &Rectangle,
    ) {
        self.button.as_widget().draw(&tree.children[0], renderer, theme, style, layout, cursor, viewport);
    }

    fn overlay<'b>(
        &'b mut self,
        tree: &'b mut Tree,
        layout: Layout<'b>,
        renderer: &Renderer,
        viewport: &Rectangle,
        translation: Vector,
    ) -> Option<overlay::Element<'b, Message, Theme, Renderer>> {
        let bounds = layout.bounds() + translation;
        BUTTONS.with_borrow_mut(|b| {
            b.retain(|(r, at)| *r != bounds && at.elapsed() < Duration::from_millis(100));
            b.push((bounds, Instant::now()));
        });
        match (&mut self.menu, &mut tree.children[..]) {
            (Some(menu), [_, state]) => Some(overlay::Element::new(Box::new(Menu { button: bounds, menu, tree: state, on_dismiss: &self.on_dismiss }))),
            (_, [button, ..]) => self.button.as_widget_mut().overlay(button, layout, renderer, viewport, translation),
            _ => None,
        }
    }
}

impl<'a, Message, Renderer> From<Dropdown<'a, Message, Renderer>> for Element<'a, Message, Theme, Renderer>
where
    Message: Clone + 'a,
    Renderer: renderer::Renderer + 'a,
{
    fn from(d: Dropdown<'a, Message, Renderer>) -> Self {
        Element::new(d)
    }
}

struct Menu<'a, 'b, Message, Renderer> {
    button: Rectangle,
    menu: &'b mut Element<'a, Message, Theme, Renderer>,
    tree: &'b mut Tree,
    on_dismiss: &'b Message,
}

/// The menu's own layout, inside the room for its shadow.
fn inner(layout: Layout<'_>) -> Layout<'_> {
    layout.children().next().expect("the menu's layout")
}

/// The room below the button, or above it when there's clearly more there.
fn room(button: Rectangle, window: Size) -> (bool, f32) {
    let below = window.height - (button.y + button.height) - GAP - EDGE;
    let above = button.y - GAP - EDGE;
    if below < 260.0 && above > below { (false, above.max(0.0)) } else { (true, below.max(0.0)) }
}

impl<Message: Clone, Renderer: renderer::Renderer> overlay::Overlay<Message, Theme, Renderer> for Menu<'_, '_, Message, Renderer> {
    fn layout(&mut self, renderer: &Renderer, window: Size) -> layout::Node {
        let (below, height) = room(self.button, window);
        let limits = layout::Limits::new(Size::ZERO, Size::new((window.width - 2.0 * EDGE).max(0.0), height));
        let node = self.menu.as_widget_mut().layout(self.tree, renderer, &limits);
        let size = node.size();
        // Lined up with the button's left, moved left when it would leave the window.
        let x = self.button.x.min(window.width - EDGE - size.width).max(EDGE);
        let y = if below { self.button.y + self.button.height + GAP } else { self.button.y - GAP - size.height };
        layout::Node::with_children(size.expand(Size::new(2.0 * SHADOW, 2.0 * SHADOW)), vec![node.move_to(Point::new(SHADOW, SHADOW))]).move_to(Point::new(x - SHADOW, y - SHADOW))
    }

    fn draw(&self, renderer: &mut Renderer, theme: &Theme, style: &renderer::Style, layout: Layout<'_>, cursor: mouse::Cursor) {
        self.menu.as_widget().draw(self.tree, renderer, theme, style, inner(layout), cursor, &layout.bounds());
    }

    fn operate(&mut self, layout: Layout<'_>, renderer: &Renderer, operation: &mut dyn Operation) {
        self.menu.as_widget_mut().operate(self.tree, inner(layout), renderer, operation);
    }

    fn update(
        &mut self,
        event: &Event,
        layout: Layout<'_>,
        cursor: mouse::Cursor,
        renderer: &Renderer,
        clipboard: &mut dyn Clipboard,
        shell: &mut Shell<'_, Message>,
    ) {
        // Before the content: a focused text field would take Esc for itself.
        if let Event::Keyboard(keyboard::Event::KeyPressed { key: keyboard::Key::Named(key::Named::Escape), .. }) = event {
            shell.publish(self.on_dismiss.clone());
            shell.capture_event();
            return;
        }
        let menu = inner(layout);
        self.menu.as_widget_mut().update(self.tree, event, menu, cursor, renderer, clipboard, shell, &layout.bounds());
        if shell.is_event_captured() {
            return;
        }
        let over = cursor.is_over(menu.bounds());
        match event {
            // The page must not scroll or take clicks under the menu.
            Event::Mouse(mouse::Event::WheelScrolled { .. } | mouse::Event::ButtonPressed(_)) if over => shell.capture_event(),
            Event::Mouse(mouse::Event::ButtonPressed(mouse::Button::Left)) => {
                // A dropdown's button does its own work: this one's closes, another's switches.
                let button = cursor
                    .position()
                    .is_some_and(|p| BUTTONS.with_borrow(|b| b.iter().any(|(r, at)| r.contains(p) && at.elapsed() < Duration::from_millis(100))));
                if !button {
                    shell.publish(self.on_dismiss.clone());
                    shell.capture_event();
                }
            }
            _ => {}
        }
    }

    fn mouse_interaction(&self, layout: Layout<'_>, cursor: mouse::Cursor, renderer: &Renderer) -> mouse::Interaction {
        let menu = inner(layout);
        if !cursor.is_over(menu.bounds()) {
            return mouse::Interaction::None;
        }
        // Never None over the menu: that would let the page under it react to the cursor.
        match self.menu.as_widget().mouse_interaction(self.tree, menu, cursor, &layout.bounds(), renderer) {
            mouse::Interaction::None => mouse::Interaction::Idle,
            i => i,
        }
    }

    fn overlay<'c>(&'c mut self, layout: Layout<'c>, renderer: &Renderer) -> Option<overlay::Element<'c, Message, Theme, Renderer>> {
        self.menu.as_widget_mut().overlay(self.tree, inner(layout), renderer, &layout.bounds(), Vector::ZERO)
    }
}

#[cfg(test)]
mod tests {
    use super::*;
    use iced::advanced::clipboard;
    use iced::widget::{Space, button, row};

    #[derive(Debug, Clone, PartialEq)]
    enum Msg {
        Toggle(u8),
        Pick,
        Dismiss,
    }
    type El<'a> = Element<'a, Msg, Theme, ()>;

    /// Two dropdowns side by side (100 x 30 buttons, 20 apart), the first one open.
    fn page<'a>(menu_height: f32) -> El<'a> {
        let b = |i: u8| button(Space::new().width(100).height(30)).padding(0).on_press(Msg::Toggle(i));
        let menu: El = button(Space::new().width(200).height(menu_height)).padding(0).on_press(Msg::Pick).into();
        row![dropdown(b(1), Some(menu), Msg::Dismiss), dropdown(b(2), None, Msg::Dismiss)].spacing(20).into()
    }

    /// The messages from the menu for an event at a point, whether it kept the event from the
    /// page, and the menu's bounds.
    fn send(events: &[Event], at: Point, window: Size, menu_height: f32) -> (Vec<Msg>, bool, Rectangle) {
        let mut page = page(menu_height);
        let mut tree = Tree::new(&page);
        let node = page.as_widget_mut().layout(&mut tree, &(), &layout::Limits::new(Size::ZERO, window));
        let viewport = Rectangle::with_size(window);
        let menu = page.as_widget_mut().overlay(&mut tree, Layout::new(&node), &(), &viewport, Vector::ZERO).expect("an open menu");
        let mut menu = overlay::Nested::new(menu);
        let node = menu.layout(&(), window);
        let (mut messages, mut captured) = (Vec::new(), false);
        for e in events {
            let mut shell = Shell::new(&mut messages);
            menu.update(e, Layout::new(&node), mouse::Cursor::Available(at), &(), &mut clipboard::Null, &mut shell);
            captured |= shell.is_event_captured();
        }
        // Nested > the group of overlays > the shadow's room > the menu.
        fn deepest(l: Layout<'_>) -> Rectangle {
            let b = l.bounds();
            if b.width == 200.0 { b } else { l.children().next().map_or(b, deepest) }
        }
        (messages, captured, deepest(Layout::new(&node)))
    }

    fn click() -> [Event; 2] {
        [
            Event::Mouse(mouse::Event::ButtonPressed(mouse::Button::Left)),
            Event::Mouse(mouse::Event::ButtonReleased(mouse::Button::Left)),
        ]
    }

    const WINDOW: Size = Size::new(800.0, 600.0);

    #[test]
    fn clicks_reach_the_menu() {
        let (m, captured, bounds) = send(&click(), Point::new(50.0, 60.0), WINDOW, 100.0);
        assert_eq!((m, captured), (vec![Msg::Pick], true));
        assert_eq!((bounds.x, bounds.y), (EDGE, 30.0 + GAP));
    }

    #[test]
    fn a_click_outside_only_closes() {
        let (m, captured, _) = send(&click(), Point::new(500.0, 400.0), WINDOW, 100.0);
        assert_eq!((m, captured), (vec![Msg::Dismiss], true));
    }

    #[test]
    fn dropdown_buttons_still_work() {
        for x in [50.0, 170.0] {
            let (m, captured, _) = send(&click(), Point::new(x, 15.0), WINDOW, 100.0);
            assert_eq!((m, captured), (vec![], false), "x {x}");
        }
    }

    #[test]
    fn a_field_opens_its_menu_again() {
        for (open, at, want) in [(false, 15.0, vec![Msg::Toggle(1)]), (false, 60.0, vec![]), (true, 15.0, vec![])] {
            let menu: Option<El> = open.then(|| Space::new().width(200).height(50).into());
            let mut field: El = dropdown(Space::new().width(100).height(30), menu, Msg::Dismiss).on_press(Msg::Toggle(1)).into();
            let mut tree = Tree::new(&field);
            let node = field.as_widget_mut().layout(&mut tree, &(), &layout::Limits::new(Size::ZERO, WINDOW));
            let mut messages = Vec::new();
            let mut shell = Shell::new(&mut messages);
            let cursor = mouse::Cursor::Available(Point::new(50.0, at));
            let viewport = Rectangle::with_size(WINDOW);
            field.as_widget_mut().update(&mut tree, &click()[0], Layout::new(&node), cursor, &(), &mut clipboard::Null, &mut shell, &viewport);
            assert_eq!(messages, want, "open {open}, y {at}");
        }
    }

    #[test]
    fn escape_closes() {
        let esc = Event::Keyboard(keyboard::Event::KeyPressed {
            key: keyboard::Key::Named(key::Named::Escape),
            modified_key: keyboard::Key::Named(key::Named::Escape),
            physical_key: key::Physical::Code(key::Code::Escape),
            location: keyboard::Location::Standard,
            modifiers: keyboard::Modifiers::empty(),
            text: None,
            repeat: false,
        });
        let (m, captured, _) = send(&[esc], Point::new(500.0, 400.0), WINDOW, 100.0);
        assert_eq!((m, captured), (vec![Msg::Dismiss], true));
    }

    #[test]
    fn the_wheel_stays_in_the_menu() {
        let wheel = [Event::Mouse(mouse::Event::WheelScrolled { delta: mouse::ScrollDelta::Lines { x: 0.0, y: -1.0 } })];
        assert!(send(&wheel, Point::new(50.0, 60.0), WINDOW, 100.0).1);
        assert!(!send(&wheel, Point::new(500.0, 400.0), WINDOW, 100.0).1);
    }

    #[test]
    fn stays_in_the_window() {
        let (_, _, b) = send(&[], Point::ORIGIN, WINDOW, 2000.0);
        assert!(b.y + b.height <= WINDOW.height - EDGE, "{b:?}");
        // Near the bottom it opens upward.
        let at = |y| Rectangle { x: 0.0, y, width: 100.0, height: 30.0 };
        assert!(room(at(100.0), WINDOW).0 && !room(at(500.0), WINDOW).0);
    }
}
