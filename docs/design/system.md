# Conductor's design system

The layer above Nuxt UI's components: the rules every screen of Conductor
follows. The brand itself, its colours, type and mark, is
[brand.md](brand.md); this file says how the screens use it.

How to read it:

- Each rule opens with its mark, on a line of its own: "Decided
  YYYY-MM-DD by the maintainers, #N." (the date the change that made it
  true merged, and that change's issue) or "Described, not decided." (how
  the app does it today, which the maintainers have not chosen).
- A rule the maintainers decided before the app meets it everywhere
  carries the date it was decided or written here, and a line "Not yet:"
  naming the places the app does not meet it yet; those places only become
  fewer.
- A line "Replaced:" or "Replaced in part:" under a rule's mark names the
  rule of the chosen design (#1383) that takes its place. What is replaced
  describes the screens of today and holds only until its screen is
  rebuilt: an old screen that is mended keeps it, and nothing new is made
  that way. Its checks run until the change that rebuilds the screen
  changes them.
- A line "Open:" names what the chosen design does not decide, or where it
  goes against a rule that stands elsewhere in the repository. A
  maintainer decides it before the screen is built; what the line says
  after "Until then" holds meanwhile.
- A rule that a machine can hold names its checks, and those checks run in
  CI. A change to a rule changes its check in the same pull request: the
  checks that read this file (`web/app/utils/designRules.test.ts`) fail
  when the file and the code disagree.
- Words in `code` are the names in the code: a key, a class, a file.

## The rules

### Who the screens are for

Decided 2026-11-26 by the maintainers, #1158.

People who use Conductor all day: several agents at once, Yolo on, the
desktop app in a wide, short window (about 2000 x 810). The screens where
a person works with an agent, its Chat view and its Terminal view, come
first: a change elsewhere never makes them slower to use.

Simpler means less to watch and less to hold in the head, never more
presses for what people do all day: one idea a screen, few things on it,
plain words.

Checks: none. What people do all day, and what comes first, are judged in
review, by walking the main task on the rendered screens (`docs/checks.md`,
the seeded day) at that window as well as at 1440 x 900 and 390 x 844.
Layout specs measure single screens at 2000 x 810, among them
`web/e2e/chat-width.spec.ts` and `web/e2e/member-strip.spec.ts`.

### The chosen design

Decided 2026-12-27 by the maintainers, #1383.

The app's screens are being rebuilt to one design, called "Your turn". Its
layout tells a person which work needs them and which work goes on without
them. On the screens a ticket, the run made for it and that run's sessions
are one thing, a piece of work, with one name and one key. The server
still keeps three records.

Work is always in exactly one of four places:

| Place | What stands there | How it looks |
|---|---|---|
| Dispatch | A ticket that has not been started. | a plain line |
| Your turn | Work that is blocked on a person, or that has finished or was stopped and can take another instruction. | a board on a lit ground, with its answers |
| Yard | Work an agent is busy with. | a dark row with its current activity |
| Done | Work that was accepted or put away. | a dimmed line |

- What happens to the work moves it between the places. A board
  stays in Your turn while anything on it still waits for a person: a
  question answered inside a plan leaves the plan to approve. The last
  answer decides where the board goes: to the Yard when an agent goes on
  with the work, and under Done when the answer accepted the work, sent it
  out as a pull request or put it away. Not now is no such answer: the
  board stays in the queue.
- What the middle does then depends on how the board got there. In the
  queue of Your turn the answered board leaves and the next one takes its
  room. A board that a person opened or started stays in the middle and
  turns dark.
- Four marks: an amber dot for work that is blocked on a person, a light
  ring for work that has finished, a green dot for an agent at work, and a
  grey ring for work that was stopped, is away or has gone quiet. They
  stand on boards and on the Grid's tiles. A row of the Yard has a narrow
  green bar that moves, and that turns grey and still when its agent has
  gone quiet. A ticket has no mark.
- Every mark, and the small Yolo switch on a row, has an accessible name.
- A state has its word as well as its mark. The word is text, never a
  badge: a board in the queue has "waits 6 min" or "finished 2 min ago"
  beside its name.
- Finished work that was put under Done comes back to Your turn when a
  colleague writes to it and its agent answers. The line under its name
  gives that reason.
- A new or rebuilt screen follows this rule and the ones after it, up to
  What the design keeps. Where an older rule says otherwise, these win,
  except where a line "Open:" says what holds.

Open: the design draws a state with no word beside its mark in these
places: a board opened in full, where the dot or the ring is alone; a
quiet tile of the Grid, where the grey ring is alone; and a row of the
Yard, where Yolo is a small lit switch. That is less than the
accessibility rule of `PRODUCT.md` asks for. A maintainer decides before
these are built. Until then the word is drawn there too. A board opened in
full has it without a time: "waits", "finished" or "stopped", as in the
queue, and "working" while an agent is at work. A quiet tile of the Grid
has the words of its row in the Yard, such as "nothing new from it for
9 min". A row with Yolo on has "yolo" beside the switch.

Open: two decisions of one crew that wait at the same moment are not
drawn. A maintainer decides how a board shows them. Until then neither may
be hidden, and the board stays in Your turn until both are answered.

Not yet: everywhere. A session, a ticket and a run have a page each, the
sidebar lists sessions by their state, and what is finished is on the
History page.

Checks: none yet. The change that builds a part of the design brings the
checks of its rule. That a mark has an accessible name is checked today by
`web/e2e/status-walk.spec.ts`.

### The three columns

Decided 2026-12-27 by the maintainers, #1383.

A window has a left, a middle and a right column, with the bar under the
last two.

| Column | What it holds, from the top |
|---|---|
| Left | Find and New work; Dispatch with its count, "for later"; Done with its count; at its foot the person's name, which opens Settings, and Phone |
| Middle | Your turn, or what a person opened: one piece of work, the box that starts work, the Yard, Dispatch, Done or Settings |
| Right | the work that is the person's turn and has no board in the middle; under it the Yard with its count, "at work" |

- Your turn is the first page. It shows up to three boards side by side.
  The rest of the queue is listed at the top of the right column, under
  "Also your turn": a name, the question and the wait on each line.
- The queue is sorted: blocked work first, finished work last. The title
  has a count for each, "4 waiting" in amber and "1 finished" in grey.
- Over a board that was opened in full, the title is Your turn when it is
  the person's move, and otherwise names who has it: "Claude Code's turn",
  or "Their turn" for a crew. While other work waits, a button back to
  Your turn, with its count, stands there instead.
- Whatever the middle holds, the top of the right column lists the work
  that is the person's turn and has no board in the middle. A board that is
  open there is not listed again. Only the Grid takes that column's room.
- With no work at all the middle is the box that starts work, and it has
  the focus. When agents work and the queue is empty the middle says
  "Nothing needs you".
- A row of the Yard has a name and a time, then the current activity, the
  agent, the machine if it is another one, and the Yolo switch if it is on.
  The list scrolls and leaves no session out. A person can drag a row to
  the top, and it stays there.
- The name of a place is a button that opens the whole place in the
  middle. The Yard opens as the Grid or as the Roundhouse, with a switch
  between them.
- The Grid replaces the middle and the right column together: the live
  list does not stay beside it. Every session has a live tile, the waiting
  ones first, and those can be answered on their tile. Filters above it
  are Waiting, Working, Crews and each folder. One Chat | Terminal switch
  serves all tiles, and the button back to Your turn stands at its head.
- The Roundhouse has one session in the middle and the live list at the
  right. It turns only on a press, such as one on another row, unless a
  person chose "Turn the Roundhouse by itself" in Commands. That row is
  there on a desktop, for a second screen, and the turning stops while the
  person types or is asked something.
- Dispatch opens as one list, grouped by folder, in the order a person
  dragged it to. Its one toolbar row has a search field, Only mine and
  Bring in an issue.
- Each side column can be folded by its edge to a strip with its counts,
  and Ctrl B does both at once. The app remembers what was folded.
- A phone has three tabs, Dispatch, Your turn and the Yard, with their
  counts, and a plus whose accessible name is New work. Dispatch and Done
  share the first tab. Your turn shows a single board, and "1 of 4" opens
  the queue as a list.
- A guest has no columns: the page is the one board that was shared.

Open: the design is drawn at 2000 x 810, with a left column of 296 px and
a right one of 344 px, and at 390 x 844. The widths between are not drawn.
The change that builds the columns asks a maintainer.

Not yet: everywhere. The app has a sidebar and one page beside it, what
waits is a list on the Needs you page, and the Yard is a page of its own.

Checks: none yet. The specs that measure at 2000 x 810 today measure the
screens of today, not three columns.

### A board

Decided 2026-12-27 by the maintainers, #1383.

A board is how a piece of work is drawn, whatever it asks: a question, a
permission, a plan, a decision, a failed task, a result, or only the next
instruction. Its ground is forest while it is the person's turn and dark
while an agent works.

It has two layouts on a desktop:

| Part | In the queue, side by side | Opened in full |
|---|---|---|
| Head | two rows: mark, name and time; then who and which folder, and the switch Chat \| Terminal | one row and no time: mark, name, key, who and which folder, the faces of the people in it, the switch, Share, and Stop while an agent works |
| Body | the talk or the terminal | the same, with a side that has the tabs Steps (a crew's), Changes, Files, Shell and Try it (where there is a page to try) |
| Foot | Yolo; at the right Not now with its clock, or Done, and Open | Yolo; then in Chat the model, the effort and the account, in Terminal who receives the keys; then Not now with its clock, or Done, when it is the person's turn |

- Under the head, one line for a fact about this work, and only when there
  is one. Ordinary facts: it works in a copy of its own, on this branch;
  it runs on another machine, or a colleague started it; it went into main
  at this time, with Take it back. Problems: the connection is lost, its
  machine is away, the program ended by itself, another Conductor holds
  it.
- Under the talk, from the top: the question, the answers, a field, the
  foot. The field takes an answer in the person's own words. Adding a file
  and Send are inside the field; Yolo and the board's other actions are in
  the foot under it.
- A press on the name renames the work. A press on the key copies its
  link.
- On a phone the switch has a third part, Changes, which holds the side.

A crew is one board:

- The head of a pair has both names as buttons, each for that member's
  Chat and Terminal, and "everyone", which writes to both.
- A larger crew has only the member being read in the head, with their
  role, and a count such as "4 in the crew". The count opens a list of all
  members, with a Stop for each one at work and Write to everyone.
- When two members each make their own version, the board has two halves,
  each with its own switch and its own Stop.

A ticket in Dispatch is a board as well, with less on it. It has no
session, so it has no Chat | Terminal, no Share, no Stop and no side. It
shows its text, its date and its owner, a field, the agents and crews to
choose from, and Start, Done, Drop and Yolo.

A person who may not act on a board sees less of it:

- A guest whose link lets them take part can write, type in the terminal
  and answer an agent's ordinary question. They can never say yes to a
  command or a plan, accept a result or publish. The board shows them what
  is asked, and names the owner as the one who answers in place of the
  buttons.
- A guest whose link is for watching has no field and no answers.
- A guest's page has Leave, and the word Chat or Terminal in place of the
  switch. It has no Stop, no Shell, no Yolo, no Share and no "everyone".
- A board that is only for reading, because another Conductor holds the
  work, here or on a machine of its own, has that word in place of the
  switch too. It has no field, no answers, no Stop, no Share, no Shell, no
  Yolo and no "everyone". The line under its head gives the reason.

The text of a lit board meets the floors of Colour and contrast in both
themes. Both contrast checks stay.

Open: only the dark look of a lit board is drawn. What it looks like in
the light theme is for a maintainer to decide before a board is built.

Not yet: everywhere. A question is answered on the session's page or on
the Needs you page, a plan and a result on the run's and the ticket's
pages, and a session's rarer actions are under More. The dark theme has no
token for the lit ground either, so no contrast check reads it.

Checks: none yet.

### The answers on a board

Decided 2026-12-27 by the maintainers, #1383.

Each answer is a button. A second line on it gives the answer's
consequence where there is one to tell: "Allow it once" and "No" have one
line.

- What a yes covers is in view before the yes. A command is shown whole,
  and a long one must be read to its end before it can be allowed. A plan
  has its lines on the board and "How it will be done" in the side. A pull
  request has its title and its text above the answers.
- One press answers one question. A board that has just taken the room of
  another ignores presses and keys for a moment and draws its answers dim,
  so that a double press or a held key cannot reach it.
- The suggested answer has the board's only bright fill. Answers keep
  their order: when the suggestion changes, the fill moves and the buttons
  do not.
- With several boards in view, only the first one has numbers on its
  answers: the first of the queue, which stands at the left. The heading
  says that the number keys answer that one. J and K go to the next board
  and the one before.
- While a person types in a terminal, none of a board's plain keys is a
  shortcut: the digits, J, K and any other plain key of a board go to the
  terminal.
- These never have a number: accepting into main, publishing, and
  permission that lasts. Always allow stands below the other answers, in
  amber.
- When other sessions ask for exactly the same thing, one more button can
  answer them too: "The same for 4 others, once each". It names every
  session it will answer and has no shortcut. The whole command or the
  whole question must be equal, not only the part in view. It is never
  offered for permission that lasts, a plan, accepting or publishing, and
  the next board still ignores the press that follows it.
- The button for a result names what it does. A ticket's work that goes
  into main has Accept and close. Work that goes out as a pull request has
  Yes, open its pull request. One agent's work in a copy of its own can
  have Accept.
- One press starts the acceptance. If main has moved, the app first joins
  the two in a copy and checks the lines again there, and only a copy that
  passes goes into main. If it does not pass, the work and main are as
  they were, and the board gives the reason.
- Work sent out as a pull request is under Done, "in review", until it is
  merged. A check that fails on it brings the work back to Your turn.
- An answer that arrived too late is reported above the new answers, with
  the reason.
- Not now moves a board to the end of the queue, where it still counts,
  and its clock sets a time for it to return. Done is for a finished
  reply: it ends the program and keeps the talk.
- Accept, Stop and Done ask for no second yes. A confirmation comes first
  only where something could not be had back: End it, deleting a record,
  and any restart that would close running sessions.

Open: which board takes the numbers after J or K, and what a digit does in
a field, are not drawn. A maintainer decides before the queue has number
keys. Until then a digit typed in a field is text, and one press has one
board as its target.

Not yet: everywhere but the Needs you page, as below. Other number keys
cannot be used for a queue:
`QuickReplyBar.vue` listens on the window, once for each bar on the page.
It skips fields and terminals, but with a bar on each board one digit
could answer several.

On the Needs you page (#1436) these hold today:

- Every board that appears, or whose question or answers change while it
  is shown, rests for a second: its answers are dim and disabled, and no
  click, tap or key answers, nor does a press begun in that second and let
  go after it. The repeats of a held key never answer.
- Once this window's own answer is taken and nothing is left to answer, the
  page leaves the board: the oldest open one takes its place, and on a
  phone the list shows. No one else's answer moves the page.
- From 1024 px, an answer of the open board shows its number in a key cap,
  the agent's own number, so that numbers may skip. None is given to an
  answer that lasts or that asks first, to a question asked at start, to
  one whose words are cut, to a dialog's "Yes, and …" or "Yes, allow …",
  to a "No" whose words speak of what lasts ("No, skip for this session"),
  to a plan with Yolo on, or to a run's decision.
- A digit in a field, a terminal, the sidebar's list, the palette or a
  run's tile, or while the pill or a dialog shows, is not the board's.
- What lasts stands under the other answers and the field, in amber, with
  one line that says so: a "No" that allows from now on as well ("No,
  always allow edits").
- A board is at most 700 px wide, and an answer's words wrap, never cut.

Checks: `answer-keys.spec.ts`, `BoardAnswers.test.ts`,
`useAnswerRest.test.ts`, `usePressInRest.test.ts` and
`useAnswerKeys.test.ts`, for that page.

### Stop, and the words that wait

Decided 2026-12-27 by the maintainers, #1383.

- Stop ends the agent's turn at once. The program and the talk remain, and
  the button becomes Go on. In Terminal it sends the key that this agent
  uses to stop, and only during a turn.
- Each member of a crew that works has a Stop of their own. The board's
  button names its reach: Stop both, or Stop all 4.
- A program that is no agent has End it in that place, and End it asks
  first.
- A message written during a turn is kept above the field, with Change and
  Take it back, and is sent when the turn ends.
- After Stop, a kept message stays held. Go on, Send it now or Take it
  back decides about it; with Go on it is sent when the next turn ends. A
  message written after Stop is sent at once and by itself; it does not
  take the held one along.

Not yet: everywhere. The Chat view has Stop turn and no Go on, and a
message written during a turn is not held after a stop.

Checks: none yet.

### The talk on a board

Decided 2026-12-27 by the maintainers, #1383.

- The person's own words are a shaded row with no face and no name.
- A colleague's words are a shaded row with their face and no name beside
  it.
- The agent's reply is plain text on the board, with no monogram and no
  name.
- What the agent did during a turn is a line for each step while it works.
  When the turn has ended the steps fold into one line, which opens.
- An answer that was given stays in the talk, with its time.
- People can write to each other in the same talk. "Only Maya" beside the
  field sends the words to that colleague and not to the agent. What a
  colleague writes to the person alone is marked as not heard by the
  agent, and Pass it on sends it to the agent.
- The rows and the field start at the board's left edge and are at most
  700 px wide.

Open: the design draws no Chat width. Whether that setting stays is for a
maintainer to decide. Until then it stays, with what people have chosen.

Not yet: everywhere. In today's Chat view a person's row has their picture
and their name, the agent's reply has its monogram and its name, and the
people's own words to each other are in the side panel.

Checks: none yet. A conversation's row names the checks of today's view.

### The bar at the foot

Decided 2026-12-27 by the maintainers, #1383.

Every page ends in one bar, 40 px high, under the middle and the right
column. The foot of the left column is as high, so the two read as one.
The bar is about the app; a fact about one piece of work is on its board.

Its parts, from left to right. The order never changes:

1. Earlier, with its key `\`, which opens the past messages with their
   times and buttons.
2. The latest message, as Saying what happened has it.
3. A problem of the app itself, in amber with a button that helps, for as
   long as it lasts and one at a time: low memory or disk, a lost
   connection, a code host that refuses, an expired sign-in. An update that
   can be installed uses this spot too, without the amber.
4. The accounts, at the right. Each has its name, a small meter and what
   is left of its tightest limit, as in "62% left". Below 10% it is amber
   and has the time it starts again. An old reading has its age, and an
   account without one says "not read yet". A press opens all limits. A
   guest does not see the accounts.
5. What this machine has left, and what the crews take of it, as in "Free:
   11 GB disk, 42 GB RAM" and "Crews: 24 GB disk, 1.5 GB RAM" (decided
   2026-12-31, #1490; until then the bar had no memory figure). A press
   opens which crew takes what. It is quiet, and amber with a mark while
   the machine is low and the next crew waits. While tests and builds wait
   for their turn it has how many, as in "In line: 2", and the panel has
   the line: each command with its crew, and since when it runs or waits.
6. Commands `Ctrl K` and Shortcuts `?`, at the right end.

- When nothing is wrong the third spot is empty: no "connected".
- The bar keeps its height, lies over nothing, and has no motion, no
  running count and no blinking. The machine's numbers change every ten
  seconds at most, in their place.
- When the window is narrow the meters are dropped first, what the crews
  take and the labels of the two menus next, and then what the machine has
  left, but while it is low. The message and the percentages stay.
- A phone has one line of 44 px above its tabs. It shows one thing, the
  first of these that there is: a lost connection, the latest message,
  another problem, the account nearest its limit. A press opens the others.
- Commands is one field that finds by name and acts on a verb. Its launch
  and run only fill in the box that starts work, because Yolo must be in
  view when an agent starts.

Not yet: the bar has no accounts: what is left of one is somewhere else.
The third spot has a lost connection and a ready update; the other
problems of the app are each somewhere else. The bar does not reach under the left
column yet, whose foot is of another height. The pages with no sidebar (a
share link's, a decision's own, Paste) have the bar without Commands and
Shortcuts, which those pages do not have. On a touch screen below the wide
layout (a phone, a tablet) the line is as it was before the bar; a narrow
window with a mouse has the bar, above the tabs.

Today, in a bar under 1300 px Earlier shows its mark alone and Commands and
Shortcuts their key alone, so that a message with two buttons keeps room
for its text. What the crews take shows from 1080 px and what the machine
has left from 840 px, each 200 px later beside a problem of the app or an
update; in a narrower bar what is left shows only while it is low and
nothing else stands. On a phone's line it does not show yet.

A lost connection (#1413), in the third spot of every page's bar:

- Its words are "No connection", then "as of 9:38; it tries again by
  itself", then the button Try now. The time is when the server was last
  heard. No number.
- It is said once the drop has lasted five seconds, counted from when it
  was noticed; a drop of a second or two, a laptop waking among them, says
  nothing. It goes when the server's stream answers.
- It stands at the right, before Commands, so that a message beside it
  comes and goes and moves nothing. Where there is no room a message gives
  way first, then its own words, a whole piece at a time from the end; never
  the button. In a bar under 600 px it stands alone, and a message waits
  behind Earlier until the connection is back.
- No page says it a second time. What was read stays as it was: no alert,
  no notice in the left column, no number taken away. A page that never read
  anything says so itself, and the bar then says nothing. A page that reads
  again by itself follows the same rule (`useReadError`). What the server
  itself says to a read (it cannot check a credential for now) is the
  page's to say too. A terminal's own card with Reconnect stays.
- The one line of a touch screen below the wide layout has "No
  connection", the time and Try now, in place of a message, which waits
  behind Earlier; where there is no room the time goes.

A ready update (#1414) uses the same spot, calm, never amber: "Version 1.5
is ready", with Update, which opens the question the button in the header
opens. A lost connection stands before it, and it shows again afterwards. It
is not a message: nothing said takes its place. Its version is never cut:
beside it, in a bar under 760 px, a message shows one button, and its text
gives way. Under 600 px there is room for one of the two: what is said
shows, and the update after it, but for the message that says once that this
update is ready, which waits behind Earlier. It is not on a touch
screen's one line, nor on a page with no sidebar, where that question is not.

Checks: `designRules.test.ts`, the line (the bar's height);
`eventsLink.test.ts` (the five seconds, a machine that slept, one stream
after Try now); `barFact.test.ts` (the words); `useReadError.test.ts` (a
page's own failed read);
`web/e2e/connection.spec.ts` (a cut connection on a session's page, the
Yard, the Roundhouse, Dispatch, Settings, Hosts, a person's page, a page
with no sidebar and a phone: said, Try now, and nothing moved; a short drop;
390 px with a mouse);
`web/e2e/update.spec.ts` (a ready update, after a word and a reload; Update;
a lost connection before it; the version whole at 640, 600 and 390 px);
`web/e2e/line.spec.ts` (the order, the height, the keys and the presses;
Earlier before anything was said; a Mac's key; a touch screen; a narrow
row; a narrow window with a mouse; a touch screen below the wide layout; a
page with no sidebar; the words of the presses at 1300 px and none under
it; a dialog's line
without the two menus; Enter and Space on its buttons where the page has
them as keys of its own);
`web/e2e/terminal-links.spec.ts` (a message with two buttons keeps its
text and both buttons beside the presses, and beside a passing word);
`web/e2e/room.spec.ts` (the machine's numbers, the panel, low, the widths);
`web/e2e/contrast.spec.ts`
(every text of the bar over its floor). Those
of Saying what happened hold for its first two parts.

### The box that starts work

Decided 2026-12-27 by the maintainers, #1383.

All new work starts in one box, which asks "What's next?". New work opens
it: the button in the left column, the plus on a phone, the row in
Commands, and the key `N`.

A switch at the top of the box has three choices, and the box opens on the
one used last. Alt 1, Alt 2 and Alt 3 change it. The switch decides what
Enter does and what else the box shows:

| Choice | Enter | What stands under the words |
|---|---|---|
| Start | starts an agent, a crew or a shell | Who and Where; Yolo beside the button, for an agent and a crew |
| Keep in Dispatch | writes a ticket and starts nothing | Where |
| Ask Brakeman | asks, and changes nothing | neither |

- Who lists the agents, a shell, the saved crews and New crew. Where lists
  the folders, and has a way to another folder or machine.
- A sentence beside Enter tells what Enter will do on this choice. On
  Start it names the agent or the crew, the folder and the branch, and
  whether it asks first or runs without asking. On the other two it says
  that nothing is started.
- On Start, an agent, a crew, a folder or a checker that is named in the
  words becomes the choice. The name is marked in the words, and so is the
  choice it made under Who or Where. Of these only a folder is marked once
  more in the sentence beside Enter. Enter waits one second after such a
  change. A name never changes the switch.
- Yolo's setting for new work comes from the one switch in Settings.
- The rarer choices wait behind one line below Who: which model, how much
  effort, which account, and further arguments.
- "In a copy of its own" is a switch under that line. It comes out beside
  Start when the folder is in use: another agent works there, a result
  there waits to be accepted, or an agent left files there that are not
  committed.
- Without words Enter does nothing. The Start button then opens the agent,
  with nothing sent to it.
- Brakeman's answer arrives as a board. Asking needs no Yolo.

Built: the box with its switch (Start and Keep in Dispatch, each showing its
key beside its name), its words, Name, Who, Where and Yolo, as a panel over
the page (a dialog to the keys). All choices shows the Launch agent
dialog over the same opening, with everything it had; whatever brings an
agent, a folder or arguments along opens that dialog.

Not yet: Ask Brakeman, whose choice is not shown and whose key does nothing;
crews and New crew under Who; names in the words that
become choices; a copy of its own for one agent (only a crew's members have
one); the plus in a phone's bottom bar. New ticket and Launch run keep doors
of their own.

Checks: `web/e2e/new-work.spec.ts`, `web/app/utils/newWork.test.ts`,
`web/app/composables/useNewWork.test.ts`.

### The words of the design

Decided 2026-12-27 by the maintainers, #1383.

A new screen uses these words, and a rebuilt screen changes to them. The
names in the code and in the records are not changed by this rule.

| Word | What it names | Instead of |
|---|---|---|
| Your turn | the queue of blocked and finished work, and the title over it | Needs you |
| waiting, finished | the two counts beside Your turn | |
| Also your turn | the rest of the queue, in the right column | |
| New work | every way to open the box that starts work | Launch agent, New ticket, Launch run |
| What's next? | the question in that box | |
| Start, Keep in Dispatch, Ask Brakeman | the three choices of its switch | |
| Who, Where | the agent or crew, and the folder | |
| Dispatch, "for later" | the tickets that are not started | |
| Yard, "at work" | the sessions and crews that work | the sidebar's list of sessions |
| Done | the work that is over, and its talk | History, Events |
| It is done when | the lines a result must hold | Acceptance criteria |
| Approve and start | the yes to a plan | Approve, then Launch |
| Accept and close | the yes to a ticket's result that goes into main | Accept, then closing the ticket |
| Yes, open its pull request | the yes to a result that goes out as a pull request | |
| Accept | the yes to one agent's result in a copy of its own | |
| Not now | puts a board at the end of the queue | |
| Stop, Go on | ends a turn, and continues after that | Stop, Resume |
| End it | ends a program that is no agent | Stop |
| Fit it to mine | takes over a shared terminal's size | Fit to my window |
| Machines | the computers agents run on | Hosts |
| Commands, Shortcuts | the menu with a field, and the list of keys | |

A piece of work goes by its own name. Three words are used for a kind of
thing: "work" for the whole, from its ticket to its result; "ticket" for
what is written down in Dispatch; "session" in Settings and wherever one
agent's or one program's session alone is meant.

Not yet: everywhere. The screens say the words in the last column.

Checks: none yet.

### What the design keeps

Decided 2026-12-27 by the maintainers, #1383.

A rebuilt screen keeps each of these:

- Every agent's session has Chat and Terminal, two views of one session
  with one press between them, and the place in the talk is kept. During a
  turn the switch takes effect at its end and says that. A session opens
  in the view used last. A program that is no agent has a terminal alone.
- Yolo is in view under its own name: beside Start in the box, and in the
  foot of the board of any agent or crew that a person may act on, in both
  views and on a phone. No menu hides it. A change during a turn applies
  from the next one, and the switch says that.
- A shared terminal has one size, which one person's window sets. When
  that person resizes their window, the size follows, as it does today.
  Every other window shows the whole grid and is never the reason for a
  new size by itself. A person who may type can take the size over with a
  press on Fit it to mine.
- The railroad names stay with their parts: Dispatch, the Yard with its
  Grid and Roundhouse, Brakeman, Yardmaster in what a crew's talk reports,
  and Switchyard in Settings. No screen names Switchman before it exists.
- Daily work takes no more presses than it did, and Chat and Terminal come
  before everything else.

Not yet: a crew's member runs in the view its crew was started in and
cannot be changed over, and an agent Conductor has no Chat for has its
terminal alone. On a session at work Yolo is a badge that says it is on,
not a switch.

Checks: none for the rule as a whole. `web/e2e/sizing.spec.ts` holds both
halves of a shared terminal's size: it follows the window that sets it,
and another window takes it with a press. What stays in view names the
checks for Yolo.

### Status

Decided 2026-11-16 by the maintainers, #918.

Replaced in part: by The chosen design. Its boards and Grid tiles have an
amber dot, a light ring, a green dot or a grey ring, and its Yard rows a
narrow green bar that moves, or is grey and still when quiet. The table
and the variants describe the screens of today. Two things stay: a state
has its word as well as its mark, and one function gives every surface a
session's state.

A session, a run's member and a task's attempt are each in one of five
states, each with one mark and one word, the same on every surface: the
sidebar's row, its folded sections and its rail, the phone's list, the
"Shared with you" list, a Yard tile, the Yard's bar and its focused
header, the session page, the Roundhouse's slide and strip, the command
palette and a guest's page.

| State | Key | Mark | Word | Means |
|---|---|---|---|---|
| Needs you | `needs` | amber dot | needs you | It asked, or something of it waits for a person's decision. Nothing moves until someone answers. |
| Working | `working` | green dot in a green ring | working | The agent is in a turn. |
| Finished | `finished` | grey ring | finished 12m ago | The agent ended its turn and waits for the next word. It is a person's move, when they want it. |
| Running | `running` | plain green dot | running | The agent reports no turns. Conductor cannot tell working from waiting. |
| Exited | `exited` | dashed grey ring | exited | The process ended. |

The variants:

- A session that is starting takes the running mark with the word
  "starting".
- A session whose host is away and that asks is `needs`, "needs you ·
  host away"; one whose host is away and that does not ask takes the
  exited mark with the words "host away".
- A session with status `exited` and an exit code other than 0 says
  "exit N" ("exit 1"); a `stopped` session, ended by a person, says
  "exited" whatever its code.
- The age of a finished turn is "finished just now" under a minute, then
  "finished 12m ago", "finished 3h ago". It ticks with the app's one
  clock, every 15 seconds. A sidebar's row says "finished" alone: its time,
  at the right, is the age. Where no time is known (a guest's page: the
  attention frame carries none) it is "finished".
- After an Enter or an answer, an agent that reports its turns is shown as
  working before it says so itself. In a run that says its agent rests (its
  running task's `waits`), it is finished until the agent says that it works.
- A run's mark in the rail is its busiest member's, in the order needs,
  working, running, finished, exited.
- A joined link that does not answer, or one revoked or gone, draws no
  mark; its line says so ("not answering"). Amber stays for needs.

The rules:

- Every surface gets a session's state from one function,
  `sessionStatus` in `web/app/utils/status.ts`, and draws it with
  `StatusMark.vue`. No component reads `attention.state` or `status` to
  pick a colour or a word. The marks' shapes and tones are one table,
  `STATUS_LOOK`, which both forms of the mark read: the mark with its
  word, and a station of a run's line diagram.
- The mark carries `data-status-mark="<key>"`, is an image named by its
  word with the legend line as its title, and is 8 px. Its word, where it
  is drawn, carries `data-status-word` and is in the muted text, never in
  a status colour.
- Green is for a live agent: `working` is the green dot in its ring,
  `running` the plain green dot, and the ring alone tells them apart; no
  other state is green. Amber is for `needs` alone. Two states of one
  colour differ in shape, so the shapes carry the state without colour.
- A finished turn's event badge is not drawn beside a session's name
  while its status says finished; where the Events feed draws it, it is
  neutral and says "finished".
- What the app cannot guess, the server says: an agent's turn signal
  (`turns` in the session listing, docs/protocol.md, "A turn's start and
  end"). The table of what a session shows after each step, and the key
  the app gives it, is `internal/session/testdata/status-table.json`,
  which the server's and the app's tests both read.
- No success fill carries text: a green fill is a mark, never the ground
  of a word.

Checks: `designRules.test.ts`, the table and the code (this table against
`STATUS_LOOK`, key by key: the mark, the word and the legend's line) and
the status map (no source but `utils/status.ts` maps a state's name to
`bg-success`, `bg-warning`, `bg-neutral-400`, `text-success` or
`text-warning`; the places that still do are listed there, each with its
reason, and the list only shrinks); `status.test.ts`;
`web/e2e/status-walk.spec.ts`.

### Runs and tasks

Decided 2026-11-16 by the maintainers, #925.

Replaced in part: by A board. On a new screen a run has no page, tabs,
graph or timeline. It is one board: a pair's members are both in the head,
a larger crew has the member being read and a count that opens the list,
its tasks are the tab Steps, and its row in the Yard says who does what.
The marks and the sentence below describe the screens of today.

A run's tasks, its members, its graph, its cards and Dispatch's card for
it speak the same language. A task's attempt that works takes its
session's mark; a task's own states have marks of their own, none of the
five:

| State | Key | Mark | Word | Means |
|---|---|---|---|---|
| Waiting | `waiting` | hollow grey square | waiting, or ready | It waits for the tasks it needs (blocked) or for what its words name (a place, its member, the prerequisites), or it can start (ready). |
| Done | `done` | check in neutral ink | done | It succeeded and its result stands. The forest fill is for the main action alone. |
| Failed | `failed` | red cross | failed | It ended without a result, and nothing is left to do on it. |
| Cancelled | `cancelled` | grey dash | cancelled | A person, or a decision, called it off. |

- A task held by a decision still open, and a failed task on which the
  engine names a command (Retry, Accept anyway; on a check that fails again
  after the fix, Once more and Take it as it is: the inbox's own rule),
  is `needs`. A decision answered and not yet applied is Yardmaster's to
  apply, not a person's.
- A running task is its attempt's session's state: working, finished,
  needs or running; running while no session is known. A task checking
  its result takes the working mark with the word "checking".
- A member takes its session's state; a member starting takes the
  running mark with "starting", one not started the waiting mark with
  "waiting to start", one that ended `exited`, and one that ended with
  an error of its own the failed mark.
- A member whose agent ended its turn while its task still waits for a
  result is not finished: it takes the running mark with "No result yet",
  and the legend says to open it and tell it how to go on.
- A run says one sentence: "2 of 6 done · 1 working · 1 checking · 2
  need you" for a run with tasks, "1 working · 2 finished · 1 needs you"
  for a run of members, and an ended run its outcome: "Succeeded",
  "Failed", "Cancelled", "Stopped", "Interrupted", or "Ended" for a run
  of members that all ended. "N need you" counts the things a person can
  act on in the run, each once: a decision that holds two tasks is one.
  A ticket's card for a run the page holds only as the ticket's summary
  says what a summary carries: "2 of 6 done · 2 need you".
- Every surface gets these from `taskStatus`, `memberStatusOf`,
  `runStatusLine` and `summaryStatusLine` in `web/app/utils/status.ts`,
  and draws a mark with `StatusMark.vue`; the marks are `TASK_LOOK`
  beside `STATUS_LOOK`. A count of a run's tasks is neutral but for what
  waits on a person (amber) and what failed (red). A run that ended is
  never green: on the Crews page its bar is neutral (stopped lighter,
  failed red) and only a live run's bar is the working green.

Checks: `designRules.test.ts`, the table and the code (the marks and words
of this table against `TASK_LOOK`); `status.test.ts`;
`web/e2e/run-status.spec.ts`.

### A run's member opens inside its run

Decided 2026-11-26 by the maintainers, #1158.

Replaced: by A board. A run has no page that a member could open inside.
In a pair, a press on a member's name in the head shows that member's Chat
or Terminal. In a larger crew the member is chosen from the list behind
the count. The board stays the same one, so the way back is never lost.

A crew's member has no page of its own that a person can get lost on: it
opens inside its run, with the way back to the run in view and in words
(the run's name), wherever it is opened from: the sidebar, the run's page,
the Yard.

Checks: `web/e2e/member-strip.spec.ts` (a member's old address lands inside
its crew before any socket opens; Back to the crew; a session that is not
the run's is not drawn in its place; the sidebar marks the member's row).

### Colour and contrast

Decided 2026-11-16 by the maintainers, #939.

Every grey is a step of one scale, the brand's `ink` (`neutral` in
`web/app/app.config.ts`, the steps in `web/app/assets/css/main.css`):
sage at 100, ink at 900, deep ink at 950, the steps between set by the
contrast they must give. No grey comes from Tailwind's zinc.

- The page and the canvas. Light pages are white (`--ui-bg`) beside a sage
  sidebar (`--ui-bg-canvas`, `bg-canvas`); dark pages are ink beside a
  deep-ink sidebar. A row on the canvas hovers to `bg-canvas-hover`, never
  to a raised tone, which vanishes into the light canvas; a chip or a
  square on the canvas takes `bg-default`.
- The text-safe status tones. Words in amber and green take
  `--ui-warning-text` and `--ui-success-text` (`text-warning`,
  `text-success`): in light the darker `#805000` and `#246B41`, in dark
  the fills themselves. A solid amber fill carries ink text. A status
  mark draws with the fills (`--ui-warning`, `--ui-success`), never the
  word tones.
- Dimmed text (`text-dimmed`) says nothing that is not said again
  elsewhere: a hint, a placeholder, a count beside its words.

The floors every text meets on the surface it is drawn on, in both themes
(`CONTRAST_FLOORS` in `web/app/utils/contrast.ts`):

| Text | Floor |
|---|---|
| Text | 4.5:1 |
| Large text (24 px, or 18.66 px at weight 700 and over) | 3:1 |
| Dimmed text on the page | 3:1 |
| Dimmed text on the canvas and the raised surfaces | 2.7:1 |

Dimmed text has two floors because Nuxt UI draws light dimmed text and
dark muted text with one step, which cannot be both. A mark (a status dot)
is held by no floor: the light amber mark is the brand's signal amber.

Checks: `themeContrast.test.ts` (every text token on every surface token
of both themes against its floor); `web/e2e/contrast.spec.ts` (each drawn
text over its real ground, on seven pages of the seeded day, both themes, at
1440 and 390, at rest and with a row hovered; `contrast-known.ts` lists
what is known faded, and it only shrinks); `designRules.test.ts`, the
floors (this table equals `CONTRAST_FLOORS`), no zinc, and the sidebar's
hover.

### One main action

Decided 2026-11-16 by the maintainers, #941.

Replaced in part: by A board and The answers on a board. A lit board's
ground is forest, so its main action is the one bright button instead. One
main action a work area stays. That the forest fill means that action, and
nothing else, holds on the screens of today.

One filled forest button a work area: a page's header, a dialog, a card.
The rest are outline or ghost. The forest fill means the view's main
action and nothing else.

Checks: `designRules.test.ts`, one filled action an area (in each
`UDashboardNavbar` and `UModal` at most one solid primary `UButton`, a
`v-if` chain's branches counted apart, a split button as one, a bound
variant not judged); `main-action.spec.ts`, the forest fill read off the
seeded day (`filledPrimaries` in `web/e2e/contrast.ts`).

### The code font for evidence

Decided 2026-11-16 by the maintainers, #941.

Ids, paths, commits, commands, keys, logs and measures are in the code
font (JetBrains Mono); sentences, names and labels are in Inter.

A line that mixes words with an id, a path or a commit keeps the code
font for that part alone, marked `data-mono="<kind>"` (id, path, commit,
command, key, log, measure); a number that ticks takes `tabular-nums`.

Checks: `designRules.test.ts`, the mono rule (`font-mono` only on code,
pre, a key, a field or an element marked `data-mono`; every other use a
count per source in `designRules.mono.json`, a list that only shrinks);
`main-action.spec.ts` reads the drawn family of sentences and ids.

### Words

Decided 2026-11-26 by the maintainers, #1158.

Conductor is used in its apps, the desktop app and the phone, from
anywhere. Its words never say it is used in a browser: they say "from
anywhere", "in the app" or "on this device". The word stays where a real
browser is meant: Open in browser, an agent's browser profile.

Not yet: words built in scripts (toasts, the palette, the events table)
are checked only where `deviceWords.test.ts` names them.

Checks: `designRules.test.ts`, the words (no "browser" in a template's text
or in an attribute written as text that a person reads: a label, a
description, a placeholder, a title; each place that still says it, or
that means a real browser, is listed there with its reason, and a new one
fails).

### Amber when someone must act

Decided 2026-11-16 by the maintainers, #941.

Replaced in part: by The answers on a board and The bar at the foot. On
the new screens amber is also for a problem of the app, for an account
with less than 10% left, and for an answer that lasts or goes against a
check. The rest stays: Yolo is never amber.

Amber is for what waits on a person: a question, a plan to approve, a
task out of attempts, a decision, a confirm that loses work, a read that
failed. Never a standing fact: a setting that is on, an agent that is not
installed, a count. The yolo badge says a setting is on, so it is
neutral wherever it is drawn, and a Yolo switch that is on is never amber.

Checks: `main-action.spec.ts`, amber: Not installed and an identified
agent's badge are neither amber nor green, the Yard's Needs you chip's
mark is amber; `yolo-badge.spec.ts`: the yolo badge in a session's header
and the mark in its sidebar row are not amber, in both themes.

### The page header

Decided 2026-11-16 by the maintainers, #934.

Replaced: by The three columns and A board. A new screen has no
`UDashboardNavbar`. Over the middle stands a title: a place's name, or
whose turn it is on a board opened in full, or the button back to Your
turn while other work waits. A board has a head of its own, in two rows in
the queue and in one row when opened in full. There is no More: the
everyday actions are on the board, and the others are in Commands. That a
name is never cut by its own buttons stays.

A page's header is `UDashboardNavbar`: the page's name first, never cut by
its own buttons (the buttons fold first); one filled action at most; on a
phone the labels fold into icon buttons, each an `IconButton` with its
tooltip, and the less used ones move into More.

Checks: `web/e2e/session-page.spec.ts` and `web/e2e/run-header.spec.ts`
(the name whole and nothing overlapping at 1440 x 900 and at 390 x 844);
the one-filled-action rule above; the tooltip rule below.

### What stays in view

Decided 2026-11-26 by the maintainers, #1158.

Replaced in part: by The bar at the foot and A board. On a new screen what
is rarely used waits in Commands, not behind More. The rest of this rule
stands, and so does what it says of a settings page.

The design draws Settings as one page behind the person's name. No section
of it folds, and a thing's state is on its row. Some rows open in place:

- a machine: who is signed in, its data folder, its log, Restart;
- a folder: the letters of its ticket keys, the sync of its issues, who
  else has it. Where Accept sends the work stays in view on the closed
  row;
- an agent: its command, what Yolo adds, its variables, whether Who offers
  it;
- an account: its name, which agent prefers it, which browser profile its
  links use, how to retire or remove it;
- Brakeman: what it may see, what it may do, and in which folders.

Open: settings behind a row go against `AGENTS.md`, which says that a
settings page folds nothing and cuts nothing, and against
`designRules.test.ts`, whose list of folds on the settings page is empty.
A maintainer decides before Settings is rebuilt. Until then every setting
stays on the page and no row hides one.

Not yet: machines, agents and accounts have pages or sections of their
own.

What a person uses all the time stays in view, one press away, under the
name people already use: Yolo, Accounts. How often a thing is used decides
whether it folds away, never how technical it looks; what is rarely used
may wait behind More or a fold, at the place it is needed.

A settings page folds nothing: its settings are the page. It is made
calmer with plainer words and a better order, never by hiding sections.

Checks: `designRules.test.ts`, what stays in view (no control bound to a
Yolo value inside a `UCollapsible`, a `UAccordion` or the forms' own fold
`MoreOptions`, and neither of the first two
on the settings page or in a card it draws; the places that still do are
listed there, each with its reason, and the list only shrinks).

### Saying what happened

Decided 2026-12-08 by the maintainers, #1270.

Replaced in part: by The bar at the foot, which this line becomes a part
of. All that is said here of a message, of Earlier and of toasts stays
true in the bar. A page's line is that bar, but on a touch screen below
the wide layout; the line there and a dialog's hold nothing else.

What happened is said where it shows: a row's state, a field's line, a
dialog's own error. What no screen shows in place is said on one line at
the foot of the page: a row of its own under the page being worked on,
never under the sidebar; on a phone above the bottom bar; while a dialog
is open, at the dialog's foot. Its height is always kept, so nothing on
a page moves when something is said, and it covers nothing.

- One message at a time. A failure holds the line in amber until it is
  dismissed. A message with a button stands until the next thing is
  said. A plain word shows for five seconds.
- What was said waits behind Earlier, with its time and its button. No
  count and no mark sits beside Earlier.
- In a page's bar Earlier is at the left and always there; what stands is
  beside it, and the plain word after that. Before anything was said it
  opens on one line: "What just happened is kept here from now on, with
  its time." In a dialog's line and that touch screen's, what stands is at the left,
  the plain word at the end, and Earlier last, once something was said.
- Nothing floats over a page: there are no toasts. Nothing on the line
  moves, counts or blinks.
- A message never repeats what the screen already shows: an action whose
  result is in view says nothing, and what a screen says in place is not
  said on the line too.

Checks: `designRules.test.ts`, the line (no source calls `useToast`;
`app.vue` mounts no toaster; the phone shell's pages say nothing on it);
`web/e2e/line.spec.ts` (the everyday loop; nothing moves and nothing
covers Send; the terminal's rows at 2000 x 810 and 1440 x 900; at rest;
a phone; a dialog, at 29 px with Earlier at its end; both themes).

### The toolbar

Decided 2026-11-16 by the maintainers, #927.

Replaced in part: by The three columns. The rebuilt Dispatch opens as one
list, which takes the place of the switch List, Board, Roadmap. Its one
row has a search field, Only mine and Bring in an issue. The Grid has a
row of its own.

Open: saved views are not drawn in the design, and it does not decide to
remove them. A maintainer decides how the rebuilt Dispatch shows them.
Until then they stay as they are, and what people have saved is kept.

A list's toolbar (a Dispatch project's) is one row, in this order: the
views (List, Board, Roadmap), search, Filter (its filters in a popover,
the filters in use as chips beside it), the count, Views (the saved views,
naming the one applied), the sort. On a phone it may take a second line;
it never scrolls sideways.

Checks: `web/e2e/dispatch-toolbar.spec.ts`.

### The list row

Decided 2026-11-16 by the maintainers, #922.

Replaced in part: by The three columns. The sidebar's rows become the rows
of the Yard, a run's task rows the tab Steps, and a ticket's row in
Dispatch is one line: its key, its name, what it waits for, whose it is
and its age. Fixed tracks stay, and so does a state said once, by its mark
and its word.

A session's row in the sidebar, and on the phone's Sessions page, has
these two lines (#1400). First its name, the face of whoever wrote last in
it with the number of unread messages, its mark, and at the far right how
long it has been in its state: "now", "4 min", "2 h", "3 d". Then what it
does, its agent, its machine if it is another one, "2 here" while others
look at it, and the small Yolo switch with "yolo" beside it if it is on.
What it asks stands between the two. Opening the session clears the face
and the number from the row; the People button keeps the number until its
chat is shown.

The rows hold still under a hand (#1400): while the pointer is over the
list, or a finger is on it, no row changes place and no new one comes in.
Words and marks change where they are, and a session that is removed goes
at once. A row that begins to ask lights up where it stands, with its mark
and "needs you", and does not grow: its question and its answers come when
the hold ends, as it moves to Needs you. One that asked already keeps them
until it is answered. The rest happens when the pointer leaves, when the
finger lifts, at a key typed elsewhere, or at Read again in the list. A
list whose rows are regrouped (a run's record read), or that has none of
them left, is let go.

A row of a list is a name line, then a meta line. Its cells sit in fixed
tracks, so that a column lines up down the list; an empty cell is kept
empty, never closed up. A state is said once, by its mark and its word,
never also by a badge or a tint. The sidebar's rows (#922), a run's task
rows (#926) and a Dispatch project's ticket rows (#927) are drawn so.

Checks: `aligned` and `uncut` (`web/e2e/layout.ts`) in
`web/e2e/sidebar.spec.ts`, `web/e2e/run-tasks.spec.ts` and
`web/e2e/dispatch-toolbar.spec.ts`; `web/e2e/yard-rows.spec.ts` (a
session's row: its time, its words, Yolo, the face, and thirty of them
reached by scrolling).

### A conversation's row

Described, not decided.

Replaced in part: by The talk on a board and A board. What follows
describes the Chat view of today and is the reference for mending it. It
is not a pattern for a new screen in these points, which hold only until
the view is rebuilt: the pictures and names on the rows, the agent's
monogram, the line of key chips under the field, and the room beside Send
for Stop turn. On a board, adding a file and Send are in the field, Yolo
and the board's actions are in the foot under it, and Stop is in the head.
The keys themselves stay: `@` for a file, `/` for a command, `Enter`
sends, `Shift Enter` makes a new line except on a phone.

A session's Chat view draws its conversation as rows, as wide as the
person's Chat width (Settings → The app: Left, the default, stops the rows
and the foot at 72rem at the column's left; Centred puts that width in
the middle; Full width fills the column), never as bubbles: a person's message is a lightly shaded
row with their picture (their initials in their tone, as the side panel
draws a person) and their name above the text; the agent's reply is one
unshaded row a turn with its monogram's square and its name; below `sm`
the picture sits on the name's line and the text starts at the row's
left. Prose is at
most 76 characters wide; a code block, a diff and a card take the row's
width. A fenced block is a framed box whose head says `<language> · <N>
lines` in the code font, with Copy at its right where its lines stand
in the reply as written but for white space at their start (a quote's
block has none); its code scrolls sideways inside the box, and its head
stays at the pane's top while the block's code is in view. A table has a line around each cell, room inside it and a shaded
head, and scrolls sideways in its own box; a task list has its boxes
where the bullets stood, as the Files preview draws both. The box to write in is one framed box, its field one row until the text
needs a second, with Send at its right foot (below `sm` the buttons wrap
to a line under the field only while Stop turn shows), ringed in the focus colour while it has the keyboard; under it one line of keys, each a chip (`UKbd`):
`@` a file and `/` a command where the box offers them, `Enter` sends ·
`Shift Enter` new line except on a phone. A tile keeps its small form.

Checks: `web/e2e/chat-rows.spec.ts` (the rows at the column's left, a
block's head and its Copy read back exactly, a table and a task list, the
keys' line);
`web/e2e/chat-width.spec.ts` (each Chat width measured at 2000 x 810, the
three alike at 1440); `web/e2e/chat-box.spec.ts` (one row, 12 px under
the last reply, a phone's Send beside the field at rest);
`web/e2e/chat-layout.spec.ts` (nothing sideways, the keys whole, at 1440,
1280 and 390, both themes).

### Cutting text

Decided 2026-11-15 by the maintainers, #653.

A text is cut (`truncate`, `line-clamp-*`) only inside a box whose width
comes from outside it: a block, a stretched flex item, or a grid track of
`minmax(0, …)`.

- In a flex column whose items are not stretched (`items-start`,
  `-center`, `-end` or `-baseline`, and every `<button>`, whose browser
  style starts its items at the start), the line that holds the cut takes
  `items-stretch` on the column, or `self-stretch` or `w-full` on itself.
  Otherwise the line is as wide as its content, and a `truncate` line's
  content is its whole text: it runs out of its row (the Needs you page's
  long titles, fixed by #912).
- In a flex row, a child that holds a cut deeper inside it takes
  `min-w-0`. The cut element itself needs none: it hides its overflow, so
  its automatic minimum is already 0.
- A name keeps its start, a path keeps its end (the file's name), an id
  keeps its start. A cut text carries its whole form in its `title`.
- A choice is never cut. A question is whole, except in the narrow
  sidebar, where it takes two lines beside its panel (#923).

Checks: `designRules.test.ts`, the cut rule (each cut's path up its
template, through the SFC parser, with the classes a `:class` names from
the string constants of `utils/`; it sees one template at a time, so what
it cannot see is listed there, and the list only shrinks); `uncut` in the
layout specs, for what crosses a component.

### Tooltips

Decided 2026-11-15 by the maintainers, #374.

An icon-only button is an `IconButton` (`web/app/components/IconButton.vue`):
a `UTooltip` over a `UButton`, whose `label` is the tooltip's text and the
button's accessible name, with an optional `kbd` for the key that does the
same. The tooltip shows while a mouse rests on the button and when Tab
brings the focus to it; never for a focus the app hands back to the button
when a menu, a popover or a dialog it opened closes (after an Escape, a
chosen item or a tap), and never at a touch, where the label stays the
button's name. A label hidden at some width (`hidden sm:inline`,
`max-sm:sr-only`, any variant of `hidden` or `sr-only`) counts as none, so
such a button is an `IconButton` too, its label inside it for the widths
that show it. An icon-only button already
inside a `UTooltip` of its own (a key in its tooltip, a side of its own)
may stay so.

A labelled button gets a tooltip where its label alone does not say what
happens. That part is for review, not for a machine: described, not
decided.

Checks: `designRules.test.ts`, the tooltip rule (a `UButton` with an icon
and no label a person reads at every width is inside a `UTooltip`; none is
allowed outside one); `web/e2e/tooltips.spec.ts` (the session page's More:
its tooltip on hover and on focus by Tab, in both themes, its menu by
Enter and by a click with no tooltip when the menu hands the focus back,
and its name and menu at a tap on a phone, no tooltip after; a Dispatch
project's Views, a popover's trigger, the same by click and by Enter).

### Fields that take an agent's words

Decided 2026-11-26 by the maintainers, #1158.

Replaced in part: by The box that starts work, which takes the place of
the Launch dialog. What a field offers stays the same, behind the line
under Who.

A field for an agent's arguments or its model (the Launch dialog's, Add
agent's, a crew member's) offers that agent's own flags and model names as
the person types, from what Conductor knows of the agent.

Not yet: Add agent's fields take free text.

Checks: `web/e2e/launch-flags.spec.ts` (Launch agent's Extra arguments and
Model, a crew member's, a trial agent's Arguments, Brakeman's Model).

### What a pull request cannot do

Decided 2026-11-16 by the maintainers, #953.

The maintainers keep a design-system page outside the repository, made
from a capture of the running app. No pull request can change it: a
maintainer publishes it at a release, by hand, a step on the release's
checklist (the body `scripts/release_draft.py ensure` gives the draft).

The capture is in the repository: `make design-capture` builds the app and
the server, drives the seeded day through every page of the pages' table,
a session, a run, a ticket and the Needs you page (with an item open, and
at zero on a server of its own), in both themes, at 1440 x 900 and at 390
x 844 (`web/e2e/look.spec.ts`, skipped unless `CONDUCTOR_E2E_LOOK=1`). The
screens stay on that machine, in `web/test-results/look/`; the values the
pages computed (every `--ui-*` token and ink step in each theme, each
status mark's word and colour, the ten texts nearest their floor) go to
`look.json` beside them. `scripts/design_drift.py` then prints what
drifted since the last release against `docs/design/system.json`: a token,
a status word or colour, a component or page added or gone, a rule whose
mark changed. At the release the maintainer reads it, publishes the
screens, and commits the new baseline written by `--write`.

Checks: none, by design: the capture is a step by hand, not a check, and
no picture is compared in CI. `scripts/design_drift_test.py` and
`scripts/release_draft_test.py` hold the report and the checklist.
