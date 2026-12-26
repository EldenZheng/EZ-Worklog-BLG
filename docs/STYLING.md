# UI styling guide

Use the existing controls and layouts before adding a new visual treatment.
The reference for floating capsules and scrolling content is the Kanban column.

## Rounded panels and overflow

- Use `shell.Panel` for an inset grey panel and `shell.PanelFrame` when its
  content supplies the padding. Both use the shared `CellCornerRadius`.
- A fixed bubble beside scrolling content floats **over** that content. Paint
  the scroll first and the bubble last. Let the scroll extend behind part of
  the bubble rather than ending at a hard, full-width blank strip.
- Reserve space **inside the scroll content** for the floating bubble and a
  small gap. At the end of the scroll, the final action must be reachable above
  a footer or below a header. Overlap must never hide the final control.
- Keep the whole scroll inside its column or panel viewport. Content may pass
  behind a capsule, but must not escape into the page's navigation or identity
  controls.
- The capsule's surface must absorb clicks so hidden controls cannot activate.
  Keep its own child buttons interactive, with a normal cursor over neutral
  areas of the capsule.
- Suppress stock scroll shadows with `shell.NoScrollShadow`. Keep the scroll
  bar along the outer edge, as in Kanban, and end it clear of a capsule that
  would cover its thumb with `shell.InsetScrollBar` (the chat's message box). A
  shade that sat hidden long enough
  for Fyne to drop its renderer keeps that theme when it shows again
  (`_fynepatch/internal/widget/worklog_scroll_shadow.go`).
- Measure a wrapping capsule at its assigned width before using its height.
- Keep the room of a control that shows only once something has loaded, when text
  or a field shares the space with it. The pickers under Send hold theirs
  (`drawFoot`, `pickersWide`), so the message box keeps its size as they come.
- Settings > Window > Transparent background uses Windows' Mica (`shell/mica.go`). It
  shows wherever the window paints nothing, so leave the gaps between panels
  unpainted and fill a panel with an opaque colour. What hides content by looking
  like the bare window (the strip over a pinned day heading) is filled with
  `shell.WindowBackground()`, which clears to Mica; the theme's background colour
  would be a solid patch on it. Take pictures of the window with `pictureFrom` or
  `captureArea`, which keep its gaps.
- Black, the default (Settings > Window turns it off), uses a solid black window
  and near-black panels. Check a new colour in it and in the regular theme. Kanban
  issue bubbles keep the regular dark theme's fill and border tints for
  readability. It takes effect the next time the app opens.

References:

- [Kanban column construction](../internal/menus/kanban/kanban.go): scroll first,
  floating heading second.
- [Floating header and content inset](../internal/shared/shell/floating_header.go):
  `FloatingHeaderLayout` and `ColumnInset.Top` / `Bottom`.
- [EZ Chats](../internal/menus/sessions/chat.go): `chatLayout` floats a
  capsule at both ends of one scroll, with its own click-absorbing `capsule`.
  Its messages sit in a `selection`, which selects text across them; a label
  inside must not be `Selectable`, nor a block scroll sideways, or it takes the
  drag for itself. The page is two rounded rectangles, the list and the chat.
  What belongs to the chat (its [figures](../internal/menus/sessions/figures.go))
  stands inside the second one behind a thin line, not in a third rectangle, and
  is left out when it would squeeze the chat.
- [Settings footer](../internal/menus/settings/sidebar.go): the matching layout
  for the Updates bubble at the bottom of the storage scroll.

## Section headings and disclosure arrows

- Use gold, bold section headings at `theme.TextSize()+4`.
- Put a section's underline on its own line **below** the heading. Use
  `shell.SectionTitle` for ordinary headings. Its separator inherits the
  app theme's muted gold, as does `widget.NewSeparator()` between content groups.
- A collapsible section with no other trailing controls uses the whole heading
  width, with its disclosure arrow at the **far right**. Use
  `shell.CollapseLine(label, nil, body, ...)`.
- Keep totals and explanatory text below the heading. Let prose wrap; do not
  stretch the sidebar to fit a path or long status message.
- Give Settings' Storage, Data + Backups and History Backup sections
  `theme.Padding()*4` of top padding. All three fold, light gold under the
  pointer and show their total in gold. All three start collapsed and keep
  the user's open/closed choice while refreshing that Settings view.
- The Updates bubble has a gold title and no extra divider around it.
- Avoid redundant captions such as "Preferred backup folder" above a location
  that is already shown in the History backup section.

## Buttons and colours

Choose buttons by their action. All roles live in
[`shell/buttons.go`](../internal/shared/shell/buttons.go).

| Action | Role |
| --- | --- |
| Write to GitHub | `GitHubButton`; `CompactGitHubButton` on cards |
| Accept a popup choice or start an update | `ConfirmButton` |
| Delete, clear or discard | `DestructiveButton`; `RemovalButtons` for a pair |
| Local save, cancel, close, fetch or refresh | Plain gold button |
| Ask the AI (Suggest, Refresh remarks, Draft email) | `AIButton`; `AIIcon` on menu rows and ticks; `AILabeledHint` on the AI setting |
| Open or start the chat about an issue | `ui.ChatIcon`, or `ui.WithChatIcon` for a line with it at the right |
| Icon-only action or Back | `QuietButton` |
| Gold icon in a panel head (+, Refresh) | `GoldIconButton` |
| Small action repeated on every row (Send now, Edit on a queued message) | `HoverTrack.Button` |

Use `DialogButtons` with the way out first and action last. Do not assign
importance colours inside a menu or use stock Fyne confirmation dialogs.
Keep storage refresh's glyph gold even though its button has no fill.

Every card of an issue carries the chat icon where its other small marks are. A
card in a popup sets `ChatIcon.Leaving` to close the popup first. A card too low
for it (a calendar block of 30 minutes or less) goes without.

EZ Chats stands in the middle of the top bar, with EZ Worklog Enhancement beside
it where the app has its source. It is the only tab with an outline when not
selected: a soft gold, so it stands out without looking selected. On a narrow
window they move beside their neighbours.

Lines in both chat menus are Kanban's neutral grey (`ColorNameInputBorder`), not
the theme's muted gold: the list has a line under every row and heading, and gold
ones took over the page. Use `divider()` there, and `shell.EdgedTagText` for a
capsule with coloured words and a grey edge. Headings and icons stay gold.

Interface transitions throughout the app take 600 ms (`widgets.MotionTime`).
Phases of a single transition share that time, and an interrupted transition
can play the portion remaining. The picked chat turns gold the way Kanban's side list does, the gold
spreading from the click and the words darkening under it: build such a list's
rows with `shell.PickRows`, which keeps each row's motion by its key across
redraws, over `shell.PickTime`. Another chat slides in over the one before
(`shell.Morph` with `Steady`), its messages fade up from behind a `shell.Cover`,
and a new message fades in (`shell.FadeIn`) while the thread glides to its end
(`shell.Steady`). The figures column fades out and in rather than vanishing.
Close and rebuild slides out beside EZ Worklog Enhancement through
`ui.Tabs.SetBeside`, a `shell.BusyButton` (`shell.NewBusyConfirmButton`) that
says Rebuilding… while it works and keeps the width it had, so the tabs beside it
stay put; `ShowTab` folds a hidden menu's tab away. Figures read by the clock
(the limits beside a chat) redraw only their own lines, and only when they say
something else (`showLimits`): a column drawn anew takes its buttons from under
the pointer.

A bar of something that runs out is gold, the warning colour from 75% and the
error colour from 90%.

Organisation colours identify organisations. Storage categories have their own
stable, distinct palette: do not cycle the organisation palette across a longer
list of categories. Use the same colour for a category's dot and meter segment.

Field focus uses the app's gold in every menu and popup. `GoldTheme` supplies
gold for the primary accent (Fyne uses it for input borders and carets), with a
translucent gold focus wash and text selection. Keep validation errors red and
use the button roles for green GitHub actions and destructive red actions. The
chats' message box has a terminal's cursor instead of a caret: a solid gold
block with its letter dark on it, for a theme with a `WorklogBlockCursor` method
(`worklog_block_cursor.go` in `_fynepatch`).

All option dropdowns use `shell.NewGoldSelect`: a muted gold field with a
rounded outline and gold chevron, opening a dark inset menu with a gold edge.
The edge is the reveal's frame (`shell.DropdownReveal`), drawn round the part
of the menu that shows, so it follows the menu's foot as it unfolds and folds
rather than appearing whole at the end. The selected row is gold with dark words and a bare check at the right. Keep
one travelling gold hover across the rows. Selection uses the top menu's
click-origin gold spread and ink transition, draining the previous row and
drawing the new check. By default the action runs immediately and the popup
starts folding at once, with no confirmation pause. Preserve search, keyboard navigation, status
colour dots, disabled states and reduced motion through the shared control.
Set `StayOpen` for Status and Report's **Worklog** selectors: selecting an
option animates the row and check while leaving the menu open. Outside click,
Escape and clicking the field again dismiss it with the usual closing motion.
`Capsule` draws the field as a small capsule for the top bar, as the GitHub
account by the bell is: a grey outline and grey words, so it does not compete
with the tabs. `Alert` fills it with the warning colour under dark words.

## Confirmations and startup notices

- Use `ui.ShowConfirmation` for a decision and `ui.ConfirmRemoval` for a
  plain-text removal prompt. The gold heading and full-gold underline sit
  above an inset message panel. Buttons keep their role's height and radius.
- Use `ui.ShowLongNotice` for multi-section notices such as “What's new”.
  It uses the same frame with a taller reading area. The body scrolls while
  the checkbox and acknowledgment button stay in the footer.
- Use `ui.ShowEditorPopup` for full forms such as the Log Work editors.
  Place Back and Save actions beside the title above the gold underline.
  The inset form panel below it controls its own scrolling. Use
  `shell.FadeQuietButton` for Back's 600 ms hover fade.
- Wrap popup preference checkboxes with `shell.GoldTickChoice` to give the
  box and its label the Kanban filter's gold hover and animated tick.
- Push progress and push results use their dedicated status popups.
- When one popup's message follows straight on from another's (a push's
  progress, a combine or rewrite question, the result, Push to PR, Create
  PR), show them in one `ui.NewPopupSequence()`. Each message keeps its own
  shape: `Progress` is the compact push spinner, `Show` a confirmation,
  `ShowInformation` the stock information notice. The popup eases to the
  next one's width and height as it slides in, and the backdrop stays.
  `ResumeProgress` goes back to the progress after a question; `Close` ends
  it. A popup closed under a modal one (an editor under its push result)
  leaves the one on top open.
- A request to the AI runs through `askAI` in Log Work (`shell.Hooks.AskAI`
  from other menus): its popup says what the AI is doing and for how long, and
  has Cancel. A failure gets a popup saying why. An email the AI drafts opens
  in `ui.ShowEmailDraft`, to edit, Copy or Ask again.
- A feature that needs a Settings field checks it with `ui.NeedSettings`
  before it runs. A missing required field gets a warning naming it, with
  Not now and Open Settings; a missing optional one (Repo folders before a
  push) also offers Push anyway. Add new fields to `shell/settings_needed.go`.
- Settings has no Save button. A dropdown or a tick saves in its `OnChanged`; a
  text field comes from `selfSaving.line` or `lines` (`settings/saving.go`),
  which saves it once it is left and says under it why a value is refused. Only
  a popup's form, such as Edit on a prompt button, keeps Cancel and Save.

## Motion and feedback

- Loading and progress bars never jump: each takes `shell.BarTime` (600 ms) to
  reach a new reading, eased at both ends, and to come and go. Do not use Fyne's
  own progress bars; `tests/button_roles_test.go` fails on them.
  - Work under way: `shell.NewLoadingIndicator`, the strip of gold bar, caption
    and percentage. On a page call its `Follow`, and it folds in and out rather
    than pushing the page down at once. In a button: `shell.BusyButton`. Both
    draw `shell.LoadBar`, which moves on from where its gold stands and as fast
    as it goes, so reports every tenth of a second stay smooth. An endless one
    swings from the middle of its track to an end in `BarTime`.
  - A line of a list with work under way (a chat its agent is working on):
    `shell.WorkBar`, that bar 3 units thick in the line's own foot, so nothing
    shifts. `PickRows.Row` takes one and darkens it on the gold row. While a
    group is folded, its heading's divider carries the bar for the lines in it.
  - A share of something: `ui.ProgressBarParts` for coloured parts, `ui.ShareBar`
    for one. Give each a slot of its own (`report/…`, `chat/<menu>/…`), named in
    `meterTab`, and draw it again under the same slot to have it move on. Bars
    that arrive with their page fill through `Arrival.FillMeters`.
- Reuse `shell.Fold` through the collapse helpers. Relayout with `shell.Reflow`
  on each frame so nearby content follows the section, as in Log Work.
- Geometry-only animations keep cached text and shapes through their final
  frame. Use `shell.Repaint` after layout; a full subtree refresh at completion
  can cause a hitch just as the motion settles.
- Keep collapse state when refreshing a section's data.
- Use the shared hover, press, tick and popup motion. Do not substitute a snap
  transition or a separate timing for the same kind of control.
- Show and close popups with `shell.ShowDialog` / `CloseDialog`, or the matching
  stock-dialog and popup wrappers. Opening takes 600 ms, including the fade
  from the picture into the live popup. The picture grows evenly out of the
  activating control while the backdrop dims, with the live controls under it
  taking clicks. Every popup moves this way, whatever its
  size. The graphics card paints the picture at full size in a frame that is
  read and never shown (`WorklogPaintAhead` in `_fynepatch`), and draws it over
  the popup's own shadow scaled with it; only a popup partly off the window is
  painted off screen instead. Closing also takes 600 ms and
  shrinks a picture read from the window back into that control, where it
  shows by then. Do not open a popup one way and close it another. It leaves
  solid and gently, speeds up as it nears the control (`closeCurve`, never an
  ease-out, which would crawl at the small end), and dissolves on the way,
  gone just before it arrives; when it is gone (a Save
  that closed its own form, a row the save rebuilt), the popup shrinks about
  its own centre. Automatic notices grow from part size about their centre. Move and scale pictures on the graphics card (`resizeOnGPU`); never
  resize or refresh a large `canvas.Image` every frame. A picture moved that
  way is drawn between pixels (`worklog_moving_picture.go` in `_fynepatch`),
  so take it with `pictureFrom`, which leaves a clear margin for its outline to
  blend into. A pressed card (`CardPress`) shrinks the same way.
- Contents that move as a popup opens (the Projects issue bubbles) wait for it:
  `Hold` their `Arrival`, then `shell.WhenOpen(win.Canvas(), arrive.Release)`
  straight after `ShowDialog`. The popup opens as a still picture, so anything
  timed to start sooner plays unseen behind it.
- Every popup is edged in gold (`AnimateOpening` sets it, through
  `WorklogSetOutline` in `_fynepatch`). The edge is drawn over the popup's
  content, since a dialog paints its own background, and the card, that
  background and the edge share the dialog corner radius (`popupCorner`), so
  the edge is one rounded outline. While the
  popup grows or shrinks the edge is part of its picture, scaling and fading
  with it. Never draw a separate outline round a moving picture: a line is a
  whole number of pixels wide and steps on its own, which shows as a jerk.
- A row of icon tools (the remarks editor's Markdown toolbar, the time
  picker's arrows) shares the filters' gold hover pill, which slides from one
  tool to the next as the pointer runs along them and holds on the last one
  across the gaps; the tools drop their own hover wash, and keep their size
  under the pointer. Tappables get this from `shell.FilterGroup`; other
  controls from `shell.HoverTrack` (`Layer`, `Member`, `Over`). Make a tool
  with a tooltip a `shell.TipCaption` member: a tooltip is an overlay, which
  takes every hover while it is up, so the caption keeps the pill lit under
  it and passes the pointer back to the track as it leaves.
- Checkboxes in a form use `shell.GoldTickChoice`, the Kanban filter's gold
  hover and drawn tick. A column of them shares one sliding hover through
  `HoverTrack.Tick`.
- The options of a list row (Send now, Edit and Delete on a queued message)
  share one sliding hover too, down the list as well as along the row:
  `HoverTrack.Button` and `HoverTrack.Icon`. `Drop` them when their row goes.
- Settings has one gold hover for each of its two panels (`hovers`), running
  between ticks, dropdowns, storage headings and list rows, with a second for
  the icons on a row. Add a control with `h.lit.Tick`, `Select` or `Button`, a
  row through `storageRows`. The track draws `InFront`, as a dropdown's field
  is filled, and holds on a control only within its `Reach`. Filled gold
  buttons keep their own fade, since gold does not show on gold.
- A button whose work takes a moment (Send test, Trigger, Save notifications) shows
  it on itself: it greys and the loading strip's thin gold bar fades in along its
  foot, inside its rounded ends, until the work is done. A button in a heading
  keeps its words, so the heading does not shift.
- A card ticked on and off at its head (a Discord rule on the Notifications
  page) lights as it turns on: its wash lightens and its edge turns gold over
  `SlowFade` (`paintCard`). Its fields stay editable while it is off, and its
  sample stays readable. A tick in a section's heading switches the whole
  section: its cards dim and their ticks grey, each keeping its own state.
- Cards a user orders (Discord rules) carry a grip (`shell.DragHandle`, the
  dots of `shell.GripIcon`) with up and down arrows below it down their left
  side. The grip shows the grab hand and has no hover; the arrows share one
  `shell.FilterGroup`, so the gold hover slides between them. Dragging the
  grip shows a ghost and a gold line where the card will land, under a
  `shell.GrabCover` that keeps the grab hand. An arrow that cannot move the
  card is dimmed and takes no hover.
- Keep the frames of a slide or fold free of heavy work. Inside a page that
  moves, update with `shell.Reflow` (layout only, well under a millisecond)
  rather than `Refresh`, which re-lays and repaints the whole subtree (about
  20 ms for a long chat, a dropped frame each time). Work that rebuilds a view
  (a chat's transcript coming in as EZ Chats slides to it) waits for the
  motion to end: `whenStill` in `sessions` queues it until the slide's final
  frame.
- Text that grows while it is shown (an agent's streamed answer) is followed by
  easing towards the end each frame (`glide` in `sessions`), never by jumping
  to it, and stops following when the user scrolls up.
- A menu taken off the bar (Settings > Menus) folds away sideways with
  `shell.Fold` (`holdTab`), and folds back out while it is open from elsewhere.
  Tab looks clip to that fold, as to the scrolling row.
- Chat messages are set for reading: `read` in `sessions` gives each message
  its own `readingTheme`: text and captions a point larger, more space between
  lines, and a terminal's font (`backend.TerminalFont`, Cascadia Mono on
  Windows), as the message box has. They use the chat's full width. What the agent writes stands in a
  black bubble (`agentBubble`), the same while it is being written; the user's
  is gold and keeps to the right; steps and notes have none. Fyne puts line spacing only between
  paragraphs; the `WorklogWrapSpacing` theme method (`worklog_wrap_spacing.go`
  in `_fynepatch`) adds it between a paragraph's wrapped rows too. Fyne draws
  an override's font but measures text in the app's, so lines broke in the
  wrong places; the `WorklogTextFont` theme method (`worklog_text_font.go`)
  makes a RichText or an Entry set and measure its text in that font. Measure
  such text with its `FontSource` (`RenderedTextSize`) or, in an Entry, with
  `WorklogTextWidth`, never `fyne.MeasureText`. A font whose one file holds every
  weight is drawn bold through a resource with a `WorklogWeight` method
  (`worklog_font_weight.go`). An
  override wraps its theme, so these methods are reached through
  `WorklogInner` (`_fynepatch/container`). A theme override reaches only what
  it holds when it is built or refreshed, so wrap each message, not the list
  that grows.
- Only show hover feedback on controls that have an action.
- A hover ends as the pointer leaves the window too: the patched Fyne sends
  `MouseOut` then (`worklog_pointer.go` in `_fynepatch`), so end it there. An
  overlay that stays up after `MouseOut`, as a tooltip does while the pointer is on
  a link in it, closes in a `PointerGone` method.

## Checking a change

Use focused geometry and motion tests for overlap, final-control reachability,
arrow alignment and intermediate fold frames. Off-screen demo renders are
allowed. Build with `build.ps1`; the user runs the app for the visual check.
Do not launch the executable, drive the mouse or capture the running app.
