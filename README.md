# Conductor

<img src="web/public/brand/conductor-logo.svg" alt="Conductor" width="320">

[![ci](https://github.com/rocksolidlabs/conductor/actions/workflows/ci.yml/badge.svg?branch=main)](https://github.com/rocksolidlabs/conductor/actions/workflows/ci.yml)
Licence: [Apache-2.0](LICENSE)

**Shared agent terminals.** Launch coding agents such as Claude Code, Codex or
Antigravity in real terminals, watch and drive them from anywhere, and share
a live session with other developers through a link. Inspired by
[webtty](https://github.com/maxmcd/webtty), rebuilt as a small server with a
Nuxt UI workbench.

Two ways to run a session:

| | Server-hosted | Developer-hosted |
|---|---|---|
| Where the agent runs | On the machine running `conductor serve` (in the desktop app, this computer) | On the computer you are at, via `conductor host`, when the server is elsewhere |
| How browsers reach it | WebSocket relay through the server | WebRTC data channel straight to your machine, with an automatic relay fallback through the server |
| Who starts it | Anyone with the workbench token, from the UI or API | You, from your shell |

Both kinds show up in the same session list, use the same share links, the same
terminal and the same in-browser file viewer.

## Quick start

Requirements: Go 1.26+, Node 22+, and the agent CLIs you want to launch on the
`PATH` of whichever machine runs them.

```bash
make deps                 # checks go/node/npm/python3, then go mod download + npm ci
make build                # generates the SPA and builds bin/conductor with it embedded
CONDUCTOR_WORKBENCH_TOKEN=change-me ./bin/conductor serve
```

Open <http://localhost:8080>: the page Connect to Conductor asks for the
workbench token and says where it is; paste it and press **Connect**. A
server with no session shows a welcome: one button that launches the first
coding agent found on this machine, the others on one line under it, and,
folded, how to bring one in from another machine and the example crews. Without `CONDUCTOR_WORKBENCH_TOKEN` the server makes a random
token at startup and keeps it in `workbench-token` in its data directory, mode
0600, while it runs: `cat ~/.conductor/workbench-token` (the default data
directory) as the server's user. The terminal and the log name the file, never
the token. Every start without a token writes a new one there; a start with one
configured removes the file. A second server started on the same data directory
while the first runs cannot keep its own generated token there, so it stops
unless a token is configured for it (or its parent reads `--print-listen`).

Host a session from your own machine instead:

```bash
CONDUCTOR_HOST_TOKEN=host-token ./bin/conductor host --server http://localhost:8080 -- claude
```

Your terminal is attached as a controller; the session appears in the UI as
`hosted`. Add `--relay-only` to skip WebRTC entirely, `--no-local` to run it
headless, or `--stun stun:host:3478` to override the ICE servers.
A server on another machine is `https://`: a plain `http://` (or `ws://`)
one that is not this machine (`localhost` in lower case, `127.0.0.0/8`, `::1`) is refused
before anything is dialed, unless `--insecure` says to go ahead, and then
the host says that what passes between it and the server (the session's
output, its viewers' keys) travels in the clear and unverified. A redirect
the server answers with is held to the same rule. The server is named by its
address alone: a `--server` (or `CONDUCTOR_SERVER`) with a user name,
password, query or fragment is refused before anything is dialed; the host
token goes in `--token` (`CONDUCTOR_HOST_TOKEN`).
`--server-is-mine`, for a server on this machine only, says that server is
yours: a window its workbench opens with no link is then one of yours and gets
the editor's Neovim (without it, only this terminal is).
`--link view` (or `control`) has the server mint a share link to the session
once it is registered, good for two hours, and prints it: the way to share a
session hosted on a switchyard, whose workbench token mints none; the line
names `kill -USR1 <pid>`, which mints another (once the first expired, or
could not be had). Either way
`conductor host` sends its server the session's chat, activity and full
details, for that server's workbench, and obeys its Stop: point it at a
server you trust.
`--ice-udp-port 7877` puts every WebRTC connection on that one UDP port and
`--ice-public-ip 192.168.1.20` advertises that address as the host's own
(`CONDUCTOR_ICE_UDP_PORT`, `CONDUCTOR_ICE_PUBLIC_IP`): what a forwarder in
front of the host needs, such as the desktop app's on Windows, which carries
the port into WSL. An agent with
no hooks and no bell can still raise the needs-input badge:
`--signal-pattern '<regexp>'` (RE2, at most 200 bytes, not matching an empty
line) is matched against the last line of the terminal after 500 ms without
output; the Launch dialog's command carries it for agents whose catalog entry
has a pattern signal. On a machine that also runs `conductor serve --config
<file>`, `--server-config <file>` names that file, so the session's Files tab
refuses it, its data directory and its catalog file as the server's own
sessions do (see the Files tab).

## The workbench

The sidebar is the session list, grouped by how hard each waits on you:
**Needs you**, **Finished** (an agent that ended its turn and waits for your
next word, "finished 12m ago"), **Working** (an agent in a turn, or one that
sends no signal) and **Exited**, a run once where its busiest member is, with a filter box and a **New work** button (**N**); **/** or
**Ctrl+K** opens the command palette (see Sidebar and keyboard shortcuts).
Its foot holds the pages, each with a tooltip that says what it is. The one
amber number there is on **Needs you**: every question, decision, plan and
task that waits on you, each once; the same number is on the folded
sidebar, the phone's first tab, the palette and the tab's title. The
sidebar's Needs you section lists every one of them with its kind's mark,
a run that waits with its item under its header. The Needs you row leaves
the nav when nothing waits and nothing was decided in the last day.

**Needs you** is also a page (`/decisions`, **G N**), built for a phone
first: the open items oldest first, each read whole before anything is done
to it, with its brief, the question, each choice with what it authorizes,
what waits on it and its evidence one tap away. An answer, a Retry or an
Approve goes through that thing's own route at the revision the item was
read at, so a choice made stale elsewhere is refused with words and nothing
is done. After an action the item shows its four steps, **Asked**, **Your
answer**, **Checked by its owner** and **Work resumed**, each done, waiting,
refused, not applicable or unknown, never guessed. A run's decision answered
and not yet applied stays under **Answered, not yet applied**, and **Decided
in the last day** lists what closed, with the way to every decision in
History. On a phone the list gives way to the open item, and a tab's first
visit lands on Needs you when something waits. **Open on your phone** (on
the page in a wide window, and in your menu) shows the page's address as a
QR code, never the token, which the phone asks for as any workbench does; on
a workbench opened at a loopback address it offers a **decision link**
instead: a control link for a run or a session, for two hours, that answers
only what it covers. Share's **Answer decisions from this link** makes one
too. A session's decision link opens on the join page's **Needs you** tab,
the terminal one tap away; a run's shows Needs you above its members and
answers their questions and the run's failed tasks, the tasks even with no
member alive, over the run's **desk** (a
connection that carries the run's decisions and no terminal), at the server
and through a switchyard it publishes to. A run's durable decision, such as
a gate, is answered on the LAN or the desktop: a link cannot answer one yet.
A switchyard's own workbench answers no decisions: they are answered where
the work runs.

Launch's **What should it do?** takes a first message for the agent: it is
typed once the agent is ready (after any startup question, such as trusting
the folder, is answered; line breaks go in as spaces), the session is named
by its first words unless you name it, and a line above the terminal says
what it waits for. Keys you type in the terminal first withdraw it.
When the workbench is served from another machine, Launch asks where the
agent runs: **On this server**, or **On this computer**, which shows the exact
`conductor host` command to paste into a terminal here (it carries your
workbench token; keep it private) and closes the dialog by itself when that
session connects. On a workbench opened over plain `http://` from another
machine that command carries `--insecure`, which the host needs for such a
server, and the dialog says that the session's output and its viewers' keys
then travel in the clear. In the desktop app, or on a workbench opened at this
computer's own address, there is one answer and the question is not asked. The workbench opens dark; the theme button at the foot of the
sidebar switches to light and remembers it. The session page shows the
terminal, a reply bar whenever the agent
is waiting (type an answer, or press the numbered buttons a Claude Code
dialog offers, read off the dialog itself), and an inspector whose rail on
its outer edge holds **People** (who is attached, their role and link, who is
typing), **Explorer**, **Changes** and **Commits** (the file browser, the git
status and the commits since the session started), **Activity** (joins,
answers, signals and link changes, with the files the agent touched as a
filter) and **Chat**; each item opens its view, the open one collapses the
panel to the rail, whose count pills still read. The panel is closed until
you open a view, so the terminal has the room; the choice is remembered for
every session, and the rail's toggle opens it on Explorer. The line under
the name reads the agent (and, for a hosted session, its machine), the
folder and the git branch, with the whole path as its tooltip; **More**
copies the session's id and, when Conductor knows it, the agent's own. The
header shows a **yolo** badge for a session launched with its agent's yolo
recipe (see [Yolo](#yolo)), and the connection as an icon while it is
healthy (its kind and round trip on hover) and in words when it is not. On
a phone, Files, Share and Fullscreen are the first items of **More**, so the
name stays whole. An ended session offers **Resume** or **Relaunch** (see
[Resume and relaunch](#resume-and-relaunch)); a link to a session the server
no longer holds opens on its name with a way to its record in History. A reply typed in a reply bar
goes in as Conductor types a crew prompt: the text, then Enter on its own a
quarter of a second later, so that an agent that reads a fast burst as a paste
still runs it.

## Sharing

On a session page press **Share**: a link good for two hours is made and
copied at once, and the dialog says where it reaches. It is **View** (watch
and open files) until you pick **Control** (types into the agent, answers
prompts) on the link: that makes a control link in its place, copies it, and
the next Share makes control too, until you pick View again. With the session published to a switchyard (the default) that is
"works from anywhere": the link is minted and checked there, and the
terminal comes to this machine over WebRTC, or through the switchyard's
relay when no direct path forms ([what a switchyard is trusted
with](#security-model-and-limits)). Below it, another link with a
role, a label and an expiry of your own. Opening Share again shows the link already made. The link URL is
`<base>/join/<token>`; the token is shown once. Guests type a display name
before joining; nothing connects until they press **Join**, so a fetched link
never exposes terminal content. Revoking a link disconnects everyone using
it, a link minted at the switchyard too, and a link that expires disconnects
them as it expires. A session that ends takes its links
with it: they stop working and leave the dialog.

One window sizes a session: your own window, never a guest's. Every other
window of it, a guest's or another of your own, shows the session's columns
and rows inside its pane: drawn smaller where they do not fit, and never
larger than that window's own text, so a session a small window sized (a
Yard tile's few rows) shows at the usual text size with room around it.
Where the window may take the size (your own, or a guest's with a control
link), the terminal's corner says who sizes it ("Sized by Nate · 212 × 54")
and **Fit to my window** takes it; the window that gave it up then shows
the same corner to take it back. A view-only link cannot take it: one line
under the grid says that another window sets this session's size. Neither window changing size moves it; only
that button does. When the window that sizes it closes, the size goes to
your other window of it, if one is open.

The base is the address you opened the workbench at (`http://192.168.1.20:8080`,
a tunnel's URL, a reverse proxy's host, with the scheme and host the proxy
forwards in `X-Forwarded-Proto` and `X-Forwarded-Host`), unless `publicUrl`
names another machine, in which case it is `publicUrl`; the default and the
example config name `localhost`, which no one else can reach, so they do not
count. Whoever you send the link to must reach the server at that address;
what reaches whom:

| The server runs | Who can open a link |
|---|---|
| on your machine, the link opened there | you |
| on your machine, a teammate on the same network | them, at your machine's address and port (`listen` binds every interface) |
| on your machine behind a home router | no one outside until the router forwards a port to the server and the link carries your public address. With `reach.mode` `auto` (the default) the server learns its public address from STUN and, once it has a TLS listener with a certificate, maps that port on the router and builds links on `https://<public address>`; until then links keep the address you opened the workbench at, and the Share dialog says so. `GET /api/reach` reports the state. A mapping is reported as mapped, never as reachable: the server's own check through the public address is refused by most home routers, so open a link once from a phone on mobile data |
| on your machine under WSL2 | through the desktop app: it forwards WebRTC into the distribution itself (a switchyard invite, or a paste invite), and WSL's default NAT mode stays as it is; you configure no Windows networking. A plain `http://` link to a server inside WSL reaches no one outside the distribution, and the public-address path (TLS and the router mapping) from WSL waits for the app to forward that listener and map the router itself |
| on a machine with a public address, or behind a reverse proxy | anyone, at `publicUrl` or the proxy's forwarded host |
| anywhere, by default | the public switchyard: this server publishes every session to `switchyard.rslabs.net` through the host protocol (`rendezvous`, on unless turned off), where it is listed as hosted by this machine and the link is minted and checked; the terminal goes between the viewer and this machine over WebRTC, through the switchyard's relay when no direct path forms. Publish only to a switchyard whose operator you trust ([Security model and limits](#security-model-and-limits)) |
| behind carrier-grade NAT or a corporate network, with publishing off | a tunnel or a reverse proxy in front of the server; or `conductor host` from your machine against a server anyone can reach |

The ICE servers play no part in a link. STUN tells a browser or a `conductor
host` its own public address and port so the two can connect the terminal
channel of a hosted session directly over WebRTC once the join page has loaded
from the server; it carries no data and does not make the server's page
reachable, which only a forwarded port, a public address or a proxy does.

**Links you open stay in the sidebar.** In the desktop app, or a browser that
holds the workbench token, a shared session opens beside your own sidebar
instead of taking the window over, and a link you have joined is kept under
**Shared with you** at the top of the sidebar (name, role, which server it was
shared through, a dot for its state, looked at again every minute). Opening
it joins at once; **Leave** keeps it; **×** forgets it. The list is kept in
this browser (`conductor.joined`, at most 20) and holds each link's token, as
the browser keeps the workbench token, so forget the links you are done with.
A link shared through a switchyard works from the app and from a browser on
the same machine, or from an origin the switchyard's `allowedOrigins` names; a
guest's browser, without the workbench token, keeps nothing.

### Switchyard

A small public Conductor run as a **switchyard** introduces machines no one
can reach: every Conductor publishes its sessions to one (`rendezvous`; the
public `switchyard.rslabs.net` unless the config names another or turns it
off), viewers join by links minted there, and the terminal goes over WebRTC
between the viewer and the publishing machine, through the switchyard's
relay for the pairs ICE cannot connect. A switchyard is trusted with the
sessions published to it ([Security model and
limits](#security-model-and-limits)); a Conductor sends it each session's
name, agent, folder name and machine name and its status and attention
state, never its chat, its activity or its command line. The desktop app
says so once, on its first start, with the way to turn publishing off
(Settings → Switchyard). A switchyard that admits
**open hosts** (`switchyard.openHosts`) needs no token from a publisher:
each address may hold `openHostSessions` live sessions (4), register
`openHostRegistrationsPerMinute` times (6) and relay `openHostRelayKBps`
(128 KiB/s) for all its sessions together; a host token (`rendezvous.token`) marks a trusted machine
outside those limits. A session such a limit refuses is tried again for a
few minutes (a slot frees as another session ends), and its Activity says
it is not shared yet and why. The switchyard launches nothing of its own:

```bash
CONDUCTOR_SWITCHYARD_OPEN_HOSTS=1 CONDUCTOR_MAX_SESSIONS=500 CONDUCTOR_MAX_VIEWERS_PER_SESSION=8 CONDUCTOR_HOST_TOKENS=a-host-token CONDUCTOR_REACH=manual CONDUCTOR_TLS_LISTEN=:443 CONDUCTOR_TLS_ACME=1 conductor switchyard --listen :80
```

That is the shape for a VPS: `reach.mode: manual` (there is no router to map;
STUN finds the address and 443 is open as it is; in `auto` a certificate is
only ordered once a router mapping exists, which a VPS never gets), the TLS
listener on 443 itself (`setcap cap_net_bind_service=+ep` on the binary, or
root), and an ACME account without an email, which Let's Encrypt accepts.

`conductor switchyard` is `conductor serve --switchyard`: the sessions,
crews, runs, catalog and integrations routes answer `403 switchyard`, and
hosted sessions, links and the events stream work as on any server, but
for the workbench token. On a switchyard it lists the sessions published
there and stops a publication (the session runs on at its home, and its
owner's next Share publishes it again), and has no role on them: it views,
controls and shares none, reports nothing for them (their attention and
events routes take the session's agent token alone), and the events stream
carries no chat or activity of them. A link to a session there is minted
by the machine that publishes it, over its own connection: a Conductor's
Share, or `conductor host --link`. It serves no workbench: its root is a landing page that says
what the server is, how a link looks, how a machine publishes to it and
whether it is up (version, uptime, the certificate's renewal, the relay),
every workbench path (`/sessions/…`, `/crews`, `/yard`, `/agents`,
`/events`, `/settings`) is a 404 page pointing at the Conductor on your own
computer, and the app is served only for `/join/<token>` and `/paste`. The
operator pastes the workbench token on the landing page to see the hosts
connected, the sessions published, the viewers and the bytes relayed this
hour (`GET /api/switchyard/status`); the token stays in that browser. `switchyard.relay: false`
(`CONDUCTOR_SWITCHYARD_RELAY=0`) turns the relay off: a viewer whose WebRTC
fails is told `relay_off` and a host that would use the relay alone is
refused. `switchyard.allowedOrigins` (host patterns, `127.0.0.1:*` and
`localhost:*` by default) lets the desktop app's own workbench join from its
loopback page: the join route answers those origins across origins and the
session WebSocket accepts them. A switchyard needs what any public server
does: a public address or a mapped port, and a certificate ([TLS](#tls)).
Its load is signaling, a few kilobytes per connection, plus the relayed
terminals; the smallest VPS carries hundreds.

**Invites.** Every link reply carries the same link as an invite,
`conductor://<host>/join/<token>` (`?http=1` for a plain-http server, which
only a loopback one may be). The desktop app registers the scheme: an
invite opens the app's own join page, which fetches the link from the
server named and connects the session there, so no page is loaded from
the switchyard. A link made on a machine that publishes to a switchyard
is minted there (over the host connection: `link` and `link_created` in
`docs/protocol.md`), so its URL and invite are the switchyard's. The Share
dialog shows both, with a copy button each; the join page takes `?server=`
(an `https://` origin, or `http://` on loopback) for the same thing in a
browser.

### Paste invites

With no server either side can reach, two blobs through any messenger do
it: the viewer opens `/paste` on any Conductor (the app's workbench, a
server of their own), makes an invite, and sends it; the person sharing
opens the session's Share dialog, **Answer a paste invite**, pastes it, and
sends the answer back; the viewer pastes that, and the terminal runs over
WebRTC between the two machines with nothing in between. Each blob is the
side's SDP with every ICE candidate gathered (`cpi1.…`, a few hundred
bytes). It works for most home-to-home pairs; a carrier NAT or an office
network on either side needs a switchyard, since there is no relay. A
session keeps at most 16 such viewers; they go with the session.

### TLS

A link that leaves your network should be `https`. The server serves the
workbench over TLS on a second listener (`tls.listen`, `:8443`) with a
certificate from Let's Encrypt through [lego](https://github.com/go-acme/lego):

- **For your public address, with nothing to configure:** `tls.acme` with no
  `domains` (`CONDUCTOR_TLS_ACME=1`). With `reach.mode` `auto` the server asks
  STUN for its public address, maps port 443 on the router to the TLS
  listener, and orders an IP-address certificate for that address (Let's
  Encrypt issues those since January 2026, as six-day certificates under the
  `shortlived` profile, proven with `tls-alpn-01` on 443). It renews after
  four days and orders again when the address changes, which makes old links
  stale: the Share dialog says so. Until the first certificate is issued,
  links keep the address you opened the workbench at and the TLS listener
  refuses every handshake; nothing self-signed is ever served.
- **For a domain:** `tls.acme.domains: ["home.example.net"]`, proven with
  `dns-01` through `cloudflare`, `exec` (a script of your own, `EXEC_PATH`)
  or `httpreq`, with `http-01` on a mapped port 80 (`reach.publicPort80`), or
  with `tls-alpn-01` on the mapped 443. Keeping the name pointed at your
  address (dynamic DNS) is yours to arrange.
- **With your own certificate:** `tls.certFile` and `tls.keyFile`, re-read
  when they change.

The plain listener stays as it is for the desktop window, local hosts and
`http-01`; there is no redirect to TLS. `GET /api/reach` reports the
certificate (`tls`: identifiers, `notAfter`, `renewAt`, `ready`, the last
error); the account key and the certificates live under `dataDir/tls`, mode
`0600`. The certificate flow is tested against Let's Encrypt's Pebble in CI
(`make test-pebble`).

## Chat beside the terminal

The inspector's **Chat** view is for the people watching a session together:
everyone on it, the owner and anyone who joined by a link, view or control.
It goes over the terminal's own connection, so it works wherever a link
works, on a `conductor host` session and through a switchyard too, and
needs no account: people are the names they joined with. Through a
switchyard it goes between the viewer and the publishing machine, which
sends the switchyard none of it; a viewer relayed through the switchyard
has it in the relayed frames, which the switchyard can read. Plain text, up to
2 KiB, links clickable; Enter sends, Shift+Enter is a new line. A
controller's **To agent** sends the message and types it into the agent,
and **Send to agent** on any message does the same later; the thread marks
what went ("Sent to agent by Nate · 08:32:40"). The session keeps the last
200 messages, joins and leaves among them, and replays them to whoever
joins; the chat ends with the session. While the tab is closed it counts
what others wrote. Chat lines are not events: they reach no hook, webhook
or feed.

When the agent needs input, its question is in the chat too, from the
agent, with its choices as buttons; a controller answers there as from the
quick-reply bar, and a line says who answered and which choice ("Answered
by Nate: Keep both"); the question keeps its choices as text, the one
picked marked. A line you typed as an answer is shown under the question
to you alone, never sent to the other viewers: the agent may have asked
for a credential. In a run's chat a member's question
comes on the member's name ("on core") and an answer from there goes to
that member.

Where the inspector has no room, the header's **Chat** button carries the
count and opens the chat as a sheet: on a phone from the bottom, two thirds
of the screen and dragging to full height, the terminal live behind it,
Return sends. A guest on a link gets the same chat beside the terminal on
their join page (the button folds it away), as a sheet on a phone; a
view-only guest reads "You are view only: what you write reaches the people
here, not the agent." and has no agent actions.

A crew run has one chat for everyone on it, over the members' own
connections: the run page's **Chat** button (and a run link's, for a guest
beside the tiles or with a member open in full) opens it as a drawer beside
the tiles, a sheet on a phone. A message says which member its sender was
looking at ("on review"). A person with control picks beside Send where a
message goes: **Chat only**, or **Also send to core**, typed into that
member's terminal as the message bar types it; a member waiting on a prompt
is skipped, with the same words; hovering a message offers **Send to…** the
same way. The run keeps the last 500 messages, replays them to whoever
joins, and keeps them in its record once it ends, read-only there; a resumed
run starts a new chat.

What you have not read shows where you are: a neutral pill with a speech
bubble on a session's row and a run's header in the sidebar, the number in
the rail square's bottom-right corner (with new events, the tooltip naming
both), one count per session and a run's own chat on its header. The count
is this browser's, kept across reloads and tabs, fed by the chat you have open
and by the server's event stream for the chats you do not (a `conductor
host` session's chat reaches that stream too, sent by the host as it is
said); it clears when you open the thread, and nothing counts for system
lines or what you sent.

## Files, clickable links and the file viewer

The inspector's **Explorer** opens on the session's working directory as a
tree: folders expand in place, files show their size, the breadcrumb runs
from the top of the path, and the box above the tree filters it as you type
or, given a path (or `path:line`) and Enter, opens that file at that line.
A crumb brings the tree back, opened down to that folder. Paths the agent
prints in the terminal are clickable too, as the view's last line says.

A file chosen in the tree, typed in the box or clicked in the terminal opens
in an **editor above the terminal**: Monaco, the VS Code editor core, with
the gutter and folding, the minimap, find and replace (Ctrl+F, Ctrl+H), go
to line (Ctrl+G); read-only for now. The editor and the terminal share the
column, stacked or side by side (a button in the editor's tab strip
switches, on a wide window), split by a bar you drag or move with the
arrow keys, the terminal keeping at least six lines stacked and a
readable width beside; the layout and each layout's split are kept per
browser.
Several files are tabs (Ctrl+Tab and Ctrl+Shift+Tab switch, Ctrl+W or ×
closes, the strip's × closes all, and a tab's menu (right-click, or Shift+F10
or the Menu key on the tab) closes the others, those to the right or the left, or all, as
VS Code's does; closing the last takes the editor away).
On an agent's page the editor's first tab is **Shell**: your own shell, in
the agent's folder (a crew member's own worktree), the shell your account
uses. The **Shell** button beside Files (More's on a phone), or **Ctrl+`**
anywhere on the page but in an open dialog or menu, opens the editor on it
with the cursor in the shell once it takes keys; Ctrl+` from the shell
puts the cursor back in the agent, bringing it back first if it is folded
away. It has no close, keeps going behind a
file's tab, a fold or another page, and ends with the session or at
`exit` (**Start again** starts a new one). The editor does not open by
itself; a share link's page and an ended or hosted session have no Shell.
**T** (Alt+T while typing in the terminal) folds the editor to its tab strip
and brings it back. The header shows the breadcrumb, the position, copy
path and open raw; for a Markdown file, **Preview** (Alt+P) shows it
rendered, Mermaid diagrams drawn, and **Source** brings the text back. A plan
Claude Code saves outside the folder (`~/.claude/plans`) opens too, from the
approval's **Open plan**, the Files tab's **Plans** entry or the path the
dialog prints, and saves back to its file. An
image shows on a checker with its size, a binary
file says so with Open raw, a URL the agent printed previews in a
sandboxed frame, a refused read says why, and a hosted session whose
machine is away says files return with it. The Yard's focused tile and a
guest's join page open files the same way, with the Files pane beside the
editor (a view-only guest gets both read-only); on a phone the editor takes
the screen and the terminal folds to a bar at the foot that says what the
agent is doing and comes back on a tap.

The Files tab's **Changes** section is the working directory's git status
with each file's added and removed lines, refreshed every few seconds while
it shows (and on demand), the totals at the foot; the Explorer marks changed
files with M, A or D. A change opens as a diff in Monaco's diff editor, side
by side or inline, the base's version beside the working directory's, with
the file itself one click away; a working directory with no repository says
so. The status and the base's version come over the terminal's connection
like a read, from the machine the session runs on, under the same file
policy and deny list. Conductor's git starts no program the repository's
configuration names, no clean filter either: a file a filter transforms
(Git LFS, git-crypt) that git has to read again is compared as it is on
disk, so it can show as changed, with its raw lines, when your own `git
status` would not. A change inside a submodule shows once the submodule's
commit moves. The status is of the folder's own working tree: the folder, or
the repository it is in; a repository whose `core.worktree` points anywhere
else lists nothing from there and says so.

A view-only guest opens nothing of a repository's `.git`, whose settings
often hold the tokens git signs in with (a `.git/config` reached through a
link or under another name included), nor a `.git-credentials`, a
`.gitconfig` or git's own files in `~/.config/git`, nor those a commit keeps;
the editor says git's files are for controllers. A controller opens them as
before.

The box at the top of the Explorer filters the tree as you type, and
reaches folders you have not opened: a search on the session's machine
lists the matching files below the tree under "In folders not opened yet"
(`.git` and `node_modules` are left out).

The **Touched** section lists every file the agent read, edited, wrote or
deleted since the session started, one row per file, the most recently
touched first, each with the latest tool, the agent, the time and how many
times it was touched; the Explorer marks them with a dot. The session keeps
that list itself (up to 2,000 files), so a page opened late, a guest or the
Yard's tile sees the whole session, not only the last events. The events come from the agent's own hooks:
Claude Code's settings get a hook on its file tools (Read, Edit, MultiEdit,
NotebookEdit and Write) that reports the files alone, so Touched fills
whether or not the agent's tool events are on; Codex's apply_patch,
Copilot's view, edit and create, Antigravity's view_file, write_to_file and
replace_file_content, Goose's write and edit, and Cursor's file edits report
theirs with their tool calls, and a shell command any of them runs names what it plainly reads or
writes (`cat README.md`, `> out.txt`, `tee`, `sed -i`); a file saved forty
times is one line. An agent without hooks reports with `conductor notify
--event file --op edit --path …` or the MCP `report` tool, as the skill
says. A file the agent changed with no hook naming it (a shell redirect,
a generator, an agent whose hooks report no paths) still shows: in a git
repository the session compares `git status` after each tool call and
lists what moved as "seen by git" (writes, edits and deletes; reads cannot
be seen this way, and what was changed before the session started is left
out). The same events are in the Activity tab and in History's feed, in
the feed only by default.

The **Commits** section lists the commits on the branch since the session
started, newest first, each with its subject, short id, author and age (a
crew member's: the commits since the run's base). A commit opens to its
message and its files with their lines; a file opens as its diff against
the commit's parent, in a tab named by the commit's short id. Nothing is
pushed from Conductor. The history is read with go-git where the session
runs, a crew's worktree included.

**Editing.** A controller edits a file in the editor and saves it with
**Save** or Ctrl+S; it is written on the machine that runs the session and
lands in Activity and Touched as your write. An unsaved tab wears a dot and
asks before it closes. If the file changed on disk since you opened it (the
agent edited it, say), the save stops and says who and when, with
**Compare** (disk and yours side by side), **Reload** (take the disk's) and
**Save anyway**. A file larger than about 960 KiB opens cut short, marked
truncated, and stays read-only, as does a binary one, a file in a repository's
`.git` (its folder, a worktree's `.git` file, wherever a link or another
spelling leads; Neovim does not open one either; a file the repository's
configuration names outside it, such as an `include.path` file or a
`core.hooksPath` folder like `.husky`, stays an ordinary file), and everything
for a view-only guest. The server's or host's `fileEdit` setting (`control`,
the default, or `off`) turns editing off for everyone.

**Comments on lines.** Select lines in the editor and a bar offers
**Comment**, **Ask the agent** and **Copy** (Ctrl+Shift+M and Ctrl+Shift+A
too). The comment goes to the session's chat as a card with the file, the
lines and your words; asked of the agent, it is also typed into the agent
as `internal/api/users.go:14-16` with the lines quoted, then your words.
Anyone on the session can comment; asking the agent needs control. A card's
**Open** shows the lines in the editor, and when they moved since (the agent
added lines above them, say) the card says "Lines moved since · now 18–20"
and Open goes there.

**Neovim in the editor.** The editor's keys are Monaco's unless you press
the **Keys** button in the tab strip and choose **Neovim**: then a file you
open is held by the real Neovim on the machine that runs the session (your
own config and plugins), shown in Monaco. Every key goes to Neovim; the
status line under the tabs shows the mode, the command line as you type it
and Neovim's messages; `:w` writes the file there (a file event by you, so
Changes and Touched follow) and `:q` closes the tab. A tab whose changes
are not written yet wears a dot and keeps its Neovim while another tab is in
front, so they are there when you come back; closing it asks first (**Save**
writes through Neovim, **Don't save** drops them), and the keymap button
waits until nothing is left unsaved. The choice is kept per
browser and is off until chosen, so nobody who never asked for Vim keys
meets one. It needs `nvim` on that machine (the button says when it is
missing), one of your own windows (not a share link or an invite; for a `conductor host` session, only with `--server-is-mine`, which says the server on this machine is yours), and the
server's or host's `fileEdit` setting left at `control`
(`CONDUCTOR_FILE_EDIT`, `conductor host --file-edit`; `off` turns editing
off for everyone). A control-link guest still edits and saves, with the
editor's own keys. A view-only guest keeps the read-only editor. A file another Vim has open, or left a swap file for
when it died, opens read-only with a banner naming that Vim and what
applies: **Edit anyway**, and once that Vim is gone **Recover** (its
unsaved text, written with `:w`) and **Delete the swap file**. Neovim's own
questions, such as `:confirm q` over unsaved changes, show their choices as
buttons. Text that comes with no key press reaches Neovim too: an input
method's committed word (not the composition on the way), a dead key's
character, dictation. The real Neovim runs with your own config and
plugins, so it is kept for your own windows: a guest through a share link or
an invite edits with the editor's own keys and **Save**, and its keymap
button says Neovim is kept for the session's own window. The Neovim child
never carries Conductor's own variables, and it keeps no ShaDa file: it
never writes one, and reads none unless your config names its own with
`'shadafile'`, which Neovim then reads once as it starts. Marks, registers
and command history do not carry from one editor tab to the next. In insert mode a plain character shows at once,
before the machine answers, then settles as Neovim has it; one Neovim has
not handled after a tenth of a second is underlined. When Neovim's text is
not the guess (an autopair, an abbreviation, a mapping) its text wins once
and the guessing stops until insert mode is left.

URLs printed by an agent are clickable, an address in its text and a hyperlink
it prints (OSC 8) alike: a single click opens it in a new tab, once (the
desktop app hands it to the system's browser), with no question asked, and a
toast says where it went with **Preview in pane** (a sandboxed iframe; sites
that forbid embedding stay blank). The pointer over a link shows where it goes
at the foot of the terminal, read from its address whatever the words it is
printed as: its scheme and host first and whole, then its path, cut at its end
when long; the address shown is the one that opens. A double-click opens it
once, and a drag that selects text, a middle or a right click or an Alt+click
opens nothing, nor does Ctrl+click on a Mac (its secondary click; ⌘+click opens
there). While the program in the terminal takes the mouse (Neovim, tmux), a
click is the program's and offers the link in a note, as before (**Open in new
tab** or **Preview in pane**), and Shift+click (⌘+click on a Mac) opens it at
once, as the hover then says; a view link's page keeps every click and opens
the link on a plain one. On a touch screen a tap opens the link at once, as a tap
does in any browser, and the toast then says where it went: there is no hover
to show it first. Only an address printed as `http://` or `https://` is a link.
A link an agent opens for you (an artifact, a pull request, a preview, a
sign-in page) goes through Conductor: `conductor open <url>`, the MCP tool
`open_url`, or the agent's own opener, which an agent with a browser set gets
as `BROWSER` unless it has one of its own (and only while
`agents.selfService` is on). The Agents page's **Links open
in** names that agent's browser (Chrome, Edge, Firefox, Brave or Safari, with
a profile for the Chromium three), so two accounts of one service, each
signed in to its own browser, each get their own links. The desktop app
opens the link there; with no desktop app, the workbench shows it in a toast
with **Open**, and a browser tab never opens anything on its own. Ten links
a minute per session, each recorded in its activity.
File locations such as `internal/api/server.go:42`, `./README.md` or Python
traceback lines are underlined when the file exists in the session's working
directory; clicking opens it in the Files tab at that line with syntax
highlighting and a copy-path button. Reads go through the
terminal connection, so for hosted sessions the file comes from the developer's
machine. Limit reads with the `fileView` setting (`view`, `control` or `off`;
`--file-view` for `conductor host`). Server sessions never serve the server's
data directory, config file or catalog file (`catalogPath`), even inside a
working directory, nor what the other Conductors on the machine keep:
`~/.conductor`, the desktop app's own directory (`conductor-desktop` or
`Conductor` in the user's config directory, and the one the app names with
`CONDUCTOR_DESKTOP_DIR` for the server it starts: on Windows its folder in the
Windows profile, under `/mnt` inside WSL), which holds its settings and their
switchyard token, and the data directory those settings name. A hosted session refuses the same files of the server on
its own machine: the data directory `CONDUCTOR_DATA_DIR` names, else the one
the server would choose (`~/.conductor`, which is refused in any case); the
catalog file `CONDUCTOR_CATALOG_PATH` names; with `conductor host
--server-config <file>`, that config file and its `dataDir` and
`catalogPath`; and for the desktop app's server, the app's own directory, its
settings file (wherever a link takes it), the data directory its settings
name and, inside WSL, `~/.local/share/conductor/data`. The Windows app's
settings are not visible inside WSL: when they move that data directory, set
`CONDUCTOR_DATA_DIR` to it in the shell that runs `conductor host`. The host
looks these up again at each request and keeps refusing what it refused
before, so a data directory moved while the session runs is refused at both
places. The server resolves a relative path against the directory it runs
in, which the host cannot know, so the host does not start when one of these
paths is relative or the config file or the desktop app's settings cannot be
read, and refuses every file while that is so later. The host knows of no
other config file, so do not run `conductor host` from a directory that
holds a server's config file without naming it.

## The Yard

`/yard` (the Wall before it was renamed; `/wall` still lands there) is a grid of live tiles, one per active session, sized so that every
session fits on screen without scrolling; tiles shrink as sessions are added.
Each tile is the session's terminal at the tile's size, filling it. One
window sizes a session at a time (see Sharing): the first of yours to open
it, then the next when that one closes. So opening the Yard sizes each
session to its tile, opening a session's page (the Yard's tiles close) sizes
it to that page, and coming back to the grid sizes it to its tile again; a
session open in two windows at once keeps the first one's size, the other
showing it scaled until **Fit to my window**. Click into a
tile and type: the keys go to that session, the plain-key shortcuts pause
while the tile has focus and the **Alt** chords still work. The chips in the
header filter tiles by state (**All**, **Needs you**, **Working**, **Finished**,
and **Running** while an agent that reports no turns, or one still starting,
is on the grid); **Needs you** counts the sessions on this grid that ask. A
tile's header is its name; its state is at its foot, and a tile that asks
says the start of its question there, the whole of it in its tooltip. The
grid takes the page at every width: answer a question from **Needs you** in
the sidebar, from the pill that **]** brings up (its **Enter** expands the
tile in place on the Yard), or in the expanded tile's own reply bar. The expand button in a tile's
header, a double-click on the header, or **Enter** on a tile whose frame has
keyboard focus expands it in place to a full-size terminal (`/yard?focus=<id>`,
so the view is linkable); **Esc**, the back arrow or the browser's Back button
return to the grid, and **Open page** goes to the full session page. The
fullscreen button turns a spare monitor into a status board.

## The Roundhouse

The Yard's second view: **Grid** and **Roundhouse** in the Yard's header switch
between the two, and the Yard's row in the sidebar stays current on both.
`/roundhouse` (`/carousel` still lands there, and **G R** opens it) rotates through the active sessions one at a time, full size and
interactive: click into the terminal and type. Rotation pauses while the mouse
is over the pane or a terminal has keyboard focus, and the interval, auto-rotate
and pause controls are in the navbar. With **Follow routed events** on, the
Roundhouse follows what the **Roundhouse jump** switch in **Alerts** routes to
it, input requests and handoffs unless you change it. It jumps to a session
that needs input and holds there for two intervals (at least 20 s) before
rotating on; click **Holding** to release it sooner. Any other routed event
moves it to its session once, without holding, and never while it holds on a
session that needs input. It never jumps away while you are typing. A film
strip under the terminal shows every session with the rotation progress, and
the footer says which session is next. Drag the strip's chips into the order
you want (or pick one up with Space, move it with the arrows and drop it
with Space); the order is kept per browser, and stepping, rotation and
"Next up" follow it, a session started since going at the end. The button
in the strip's corner shows the strip as thumbnails instead: the screens of
the current session and its neighbours as text, read every second from the
views the Roundhouse already has, the idle mark for the rest.

## Sidebar and keyboard shortcuts

The sidebar lists the agents you can talk to, the sessions, ordered by what
needs you: **Needs you**, then **Running**. Sessions launched together are a
run, listed once as one block where its most urgent member is, never split:
the crew's name (or the run's own) and its start time on top, which open the
run page, and its sessions beneath, joined by a line, the one asking first;
an exited member stays inside with its **Resume**. In Needs you a run shows
only the members that ask and one line for the rest ("and 2 more · 1 working
· 1 finished"), which shows them all for the visit (a click, or **Enter**
once **J** reaches it). The crew itself, the plan
the run came from, is not listed (it lives on the Crews page). A session
another machine hosts here (`conductor host`) says so on its row, a laptop
and the machine's name; this server's own say `server`. A row puts its name
on one line across the row with its status mark at the end, and below it
the agent's initials as a small chip, agent · where · how long, and the
status's word last ("finished 12m ago"); the path is the row's tooltip and the session page's. The
links shared with you (see Sharing) sit below your own sessions, and
**Exited** folds to one line. Every section folds from its header, which keeps
its count and a preview of what is inside; the choice is remembered per
browser (`conductor.sidebar.folds`), Exited starts folded, and Needs you opens
again by itself when a new prompt arrives. The run of the page you are on is
marked and scrolled into view; nothing is filtered out for it. A session
launched with yolo carries the **yolo** badge. Hovering a row offers
**Share**, **Stop** and **More** in place of the dot; a run's header offers
**Share run**, **Stop run** and **Open run**, and a member its own Share and
Stop. Stop asks first, in the row ("Stop docs-sweep? Its terminal closes.
Resume brings the conversation back from Exited."). A right-click, or a long
press on a touch screen, opens the same menu as More: Open, Open the run (a
member), Share…, Show in the Yard, Stop…. A prompt is answered in the row:
its choices are numbered buttons (1 Yes, 2 No), a free-text prompt gets a
reply field where Enter sends; the answer goes over a short-lived connection
as the Yard's does, and the row moves on as the prompt clears. A hosted
session whose host is away keeps its prompt, disabled, with "The host is
away". In a sidebar narrower than 280 px a row shows two lines of
its question, and the whole question with its choices or its reply field
opens in a panel beside the row, to the right of the sidebar: while the row
has the focus, or from its **Answer** button, which moves the focus into the
panel; **Escape** closes it, and **1**–**9** answer the focused row as
before. At 280 px and wider, and on the phone's list, the question is whole
in the row.

**The command palette** is the sidebar's row actions and its Needs you
from anywhere: **Ctrl+K** (**⌘K** on a Mac) or **/** on any page, **Alt+/**
while typing into an agent (⌘K too on a Mac; Ctrl+K stays the shell's
kill-line), and the rail's search button. It opens over the page on what
needs you first: each waiting session with its question and its choices as
numbered buttons, then the page's own actions (Share, Stop, the marks, the
inspector's views and the open tabs on a session page, and with a file open
the editor's Keys → Neovim, Save, Close file and Ask the agent about the
selection; Message the crew…, the
view, the chat and the members on a run page; the chips on the Yard, the
rotation on the Roundhouse, Launch on Crews, History's Search and Live, Save on
Settings), then Running, Exited (folded to a line), Runs, Shared with you,
Artifacts, Go to and every other action. Typing filters the rows, the match
marked; **↓** moves into the list, where the sidebar's keys work on the
focused row: **J K** move, **Enter** opens or runs, **1–9** answer its
prompt (a digit typed into the box is a search), **R** opens a member's run,
**S** shares, **Shift+S** copies a view link at once, **X** asks to stop
(Enter stops, Escape cancels), **→** reveals the row's actions and **←**
folds them, **Ctrl+Enter** opens in a new tab, **Shift+Enter** shows it in
the Yard, **Escape** goes back to the box and, from there, closes. A first
character picks a kind: **>** actions, **#** runs and crews (Enter opens a
saved crew's launch sheet, and only its Launch starts a run; Launch named
under → takes the run's name first), **:** files (`path` or
`path:line` opens in the page's editor, then the open tabs, the changes,
the commits, the files touched lately across sessions, the artifacts),
**@** people, **!** events, **?** the shortcuts. A line that starts with a
verb and names one session, run or crew reads as one row that nothing runs
before Enter: `stop docs`, `share docs view`, `answer review 2`, `reply
review looks good`, `broadcast nightly ship it`, `run docs-crew as
tonight`, `resume docs`, `open src/main.go:12`, `mark docs working`, `go
yard`, `say docs looks good` (a line typed into a session that is not
asking; its owner says when the line was entered, refuses one into a
session that asks meanwhile, and the refused line waits in the row's field), `launch claude in ~/work`. Nothing is fetched when it opens; what
was used lately ranks first within its group (`conductor.palette.recent`).
**]** and **[** (**Alt+]** / **Alt+[** in a terminal) step through the
sessions that need you without opening the palette: a pill at the top of
the window shows the agent, the name, the question, "n of m" and the
choices as numbered buttons for four seconds; **1–9** answer it there,
**Enter** opens the session, **Escape** dismisses it. In the list **I**
types a line into a running session; **Answer all** at the top of Needs
you answers the same question asked by several sessions in one go; **Stop
every session that is done** and **Clear the new-event badges** sit under
**>**. On a session page **S** shares it and **X** asks to stop it
(**Alt+X** in its terminal), and **Ctrl+`** opens its Shell tab, or from
the shell goes back to the agent; **G S** opens Settings in the desktop app
(**Alt+,**); **\\** (**Alt+\\** in a terminal or a field) opens Earlier, what
the line at the foot of the page said, with its buttons. A link can name a view: `?tab=files|chat|activity|people`
on a session page, `?view=grid|graph|timeline|tasks` on a run page (`&task=`
names the task shown),
`?filter=all|needs|running` on the Yard. **Alt+Q** leaves a terminal's
focus on the Yard and the Roundhouse everywhere (Alt+Esc too, except on
Windows, which keeps that one for its windows); the shortcuts modal
(**?**) shows the chords of the system you are on and says what that
system or its browser takes before the app sees it (Firefox's Ctrl+B, the
browser's Ctrl+Tab and Ctrl+W, the Mac's Option+letter).

The sidebar collapses to an icon rail with **Collapse to the rail** in your
menu, the divider, or **Ctrl+B** (**⌘B** on a Mac). On the rail a square is a session (its agent's
initials, solid while it needs you, dashed once exited), a capsule is a run
with its sessions inside (the play icon amber while one needs you), and the
corners say the rest: top right the state (amber needs you, green running,
grey idle), bottom right new events on it (the badges the Alerts rules route
to the sidebar), bottom left where it comes from (a laptop for another
machine, a globe for a link shared with you). The session open on the page
carries a primary bar down the rail's edge beside its square, and two
squares never look the same: two of one agent show their folders' letters
instead of the agent's initials, with an ordinal top left when the letters
still match. Two
counts sit on top: how many
need you, then how many have new events. The order is the list's: needs you,
running, shared, exited; loose exited sessions fold into **+N**, which opens
the full sidebar on Exited. Every shape has a tooltip naming it in words
("users api · run started 08:31 · review needs you · core running · lead
exited"). The rail keeps the mark, Launch, a search button that opens the
command palette, the pages (the Yard's count as an amber chip) and
your menu. The panel button at the bottom of the rail brings the
full sidebar back, as does **Ctrl+B**. The full sidebar opens at 17.5 rem
(280 px) on every screen, wide enough for each row's name, question and
choices, its header the mark, "Conductor" and your menu (a wider font
shortens the name first); drag its right edge to narrow it to 16 rem
(256 px) or widen it, up to 26 % of the window but never less than 21 rem
(336 px), and on to the window's left edge for the rail; a double-click on
the edge returns it to 280 px, and a narrower window keeps it within that
window's bounds. The full sidebar's foot is the pages as six
tiles in two rows, an icon over each name: **Needs you** (its number on the
corner while something waits), **Yard**, **Crews**, **Dispatch**, **Brakeman**
and **More**, which holds **Agents**, **History** and, in the desktop app,
**Settings**. A tile's tooltip, on hover and on keyboard focus,
says what the page is and its key. Until the server has said whether it has
Brakeman its tile's place is held empty, so nothing moves when it fills; a
server without Brakeman puts More in its place, and a switchyard, which keeps
no inbox, shows no Needs you tile. A width you dragged is kept as you left it. The mode and the full sidebar's width are
remembered per browser (localStorage keys `conductor.sidebar.mode` and
`conductor.sidebar.width`, in rem; a hidden sidebar from an earlier version
becomes the rail, and a width an earlier version saved, under
`conductor.sidebar.size`, is dropped once). On a phone the list is the home screen, not a drawer (`/sessions`):
the filter on top, prompts answered in place with full-width buttons, a row
opening its page and **Back** returning to the list; a long press on a row
opens its actions as a sheet (Open, Share…, Show in the Yard, Stop…; a run's
header: Open run, Share run, Stop run), Stop asking again, and there are no
swipe actions. The pages sit in a bar at the foot: Needs you, Sessions, Yard
(with the count), Crews, and under More: Dispatch, Brakeman (where the server
has it), Agents, History, Settings (in the desktop app), Alerts (the two
switches, ending with **All alert rules**, which opens the Alerts panel) and
your menu. **F** toggles fullscreen on
every page (**Alt+F** in a terminal); every page header has the button (where
the browser can do it), and the key is ignored while you type in a field or
have a select focused. Press **?** (or **Keyboard shortcuts** in your menu,
behind your initials beside the sidebar's name, with **Your name…**, **Toggle
theme**, **Workbench token…** and **Forget token**, and in the sidebar
**Alerts…**, which opens the Alerts panel, and **Collapse to the
rail**; the foot holds only the pages) for the list of shortcuts on the current
screen. The list itself takes keys once
a row has the focus (**↓** from the filter puts the first there; a click or
Tab, any): **↑ ↓** or **J K** move, **Enter** opens the session or the run
from its header, **1**–**9** answer the focused row's prompt as on its page,
**R** opens a member's run, **S** shares, **X** asks to stop in the row
(Enter stops, Escape cancels), **Escape** leaves the list. The Yard's J and
K and the quick reply's digits never see a key the list took.
Plain keys reach the agent while a terminal has focus, so they only work
outside it; hold **Alt** with the same key (**Alt+N**, **Alt+Y**, **Alt+←**)
to use a shortcut without leaving the terminal. Your display name defaults to
the server's user and can be changed from the person button in the sidebar.

**Copy and paste in a terminal** work as in Windows Terminal: **Ctrl+Shift+C**
(or **Ctrl+Insert**) copies the selection, **Ctrl+C** on a selection copies it
and clears it (with nothing selected it is still the interrupt), and
**Ctrl+Shift+V**, **Shift+Insert** or **Ctrl+V** paste, as one bracketed paste
when the program asked for that. A right-click copies a selection and
otherwise pastes; **Shift+right-click** opens the terminal's menu (Copy,
Paste, Select all, and **Right-click pastes**, which turns that off so a
right-click opens the menu, kept per browser). While the program asks for
the mouse (Codex's TUI does), a click, a drag, the wheel and a right-click are
the program's, as in Windows Terminal; **Shift+drag** still selects and
**Shift+right-click** still opens the menu (on a Mac those are the program's
too, and **⌘C** and **⌘V** still copy and paste). A view link copies and never
pastes. On macOS **⌘C** and **⌘V** stay as they are; on Linux a middle-click
pastes the selection as the browser does.

## Events and hooks

Every session's process gets `CONDUCTOR_NOTIFY_URL` and `CONDUCTOR_NOTIFY_TOKEN`
in its environment, and `conductor notify` reports with them: an attention
state (`--state needs_input`, `working`, `done` or `clear`) or an event
(`--event progress`, `artifact`, `handoff`, `tool_use`, `tool_denied` or
`error`). Outside a Conductor session the command exits silently, so it is
safe to install globally. An attention report (the state flags, `--event` with
an attention word, or a hook mapped to one) that the server answers `429` is
tried again after 0.1, 0.25, 0.5, 1 and 2 s, within the 5 s the command takes
at most; an event is tried once. Sessions that need a human show an amber
**needs input** badge, move to the top of the sidebar, count in the tab title,
can raise a notification on this device, and say their question at their tile's foot on the Yard. Claude Code's
dialogs (a tool's permission, the plan's approval, AskUserQuestion's choices)
offer their own choices wherever the prompt is shown, read off the dialog as
it is drawn: a choice that changes the permission mode (auto mode, accept
edits, bypass permissions) gets no number key and is never filled. Every
choice is drawn alike unless the agent itself recommends one, its label
ending "(Recommended)": that one alone is filled. A permission question whose dialog the screen does not show (a hosted
session's) is answered in the terminal. Every report also lands in the session's
activity log and in the live feed, **History**'s second view.

History's **Live** view (`/history?view=feed`, **G E**, **Alt+E** in a terminal) is
the live feed; History opens on its Search, and its view switch, under the
title, holds both. The feed lists the events
newest first in groups of one minute: the time, the event's icon, who reported
it (a crew member as `<crew> / <member>`), what happened and the one thing to
do about it (**Answer** a question, **Open run** for a handoff, **Open** an
artifact). Beside it: the last hour as bars per minute (what needs you,
handoffs, errors and the rest, as the tab saw them), where each kind of event
goes now (**Edit routing** opens Alerts), and whether each agent reports (folded
under **Which agents report**). The feed is this browser tab's: it says "What
agents report, from the moment this page opened.", keeps the last
500 events in memory and starts empty at each load. An artifact's URL becomes
a link only when it is `http(s)`. The Events page is retired: an old link to
`/events` lands on History's **Live** view, its Routing tab on the Alerts panel over
the feed, and its Integrations tab on Agents' Reporting to Conductor.

**Alerts** is one panel at the right of the window, opened by **Alerts…** in
your menu or the command palette, by **All alert rules** in the phone's More,
or by `?alerts` on any page's address (an old link to the retired Events
page's Routing tab opens it over History's feed). On top are the two switches, a
notification on this device and a chime, for when a session needs input and for the events
routed to This device. While Brakeman runs in the background a third switch,
**Brakeman's background briefs with a decision**, says whether such a brief
alerts on this device (on unless you switch it off; Brakeman, In the
background). Under them, **Where each event goes** lists the ten events
grouped by how loud they are (needs you, worth knowing, background), each
with its destinations as switches: a labelled badge on its session in the
sidebar and on its Yard tile (until the session reports `working` or
`needs_input`, or you open it), a notification on this device with the chime (as
switched on above), a Roundhouse jump while it follows, and a line in the
live feed. Routes are saved on this device.

**Reporting to Conductor** is a section of the **Agents** page, under the
cards. Each card says whether its agent reports: **Reports to Conductor** (its
hooks are installed, or a launch from this server injects them), **Not set
up** with a **Set up** link to its row in the section, **Experimental**, or
**No hooks** for an agent with no adapter, which reports by the bell or a
screen pattern. The section is a table of the hook adapters (one adapter can
serve many agents of the catalog): whether their hooks reach them, what they
report, where an install writes, and **Install on this machine**, with the
snippet of an agent nothing wires open below, then the Conductor skill. An
old link to the retired Events page's Integrations tab opens it.

**Wired at launch.** Conductor has a hook adapter for every built-in agent but
the shell. At startup `conductor serve` writes the hook files into `hooks/` in
its data directory, naming its own binary, and an agent whose catalog signal
is `hook` gets them when the server launches it, with nothing written to the
agent's own config: Claude Code through `--settings`, Codex through
`-c notify=…`, pi through `--extension`, aider through its notification
environment variables. `conductor host --agent <id> -- <command>` does the same
on your machine, with the hook files in `~/.conductor/hooks` (an older
`~/.local/state/conductor/hooks` is kept while it exists). `conductor serve`
warns and goes on when it cannot set the modes of the files in a `hooks/` of
its own (0600 files in a 0700 directory); a `hooks/` that belongs to another
user stops it before anything is written there, root included, since those
files choose the commands agents run.

**At rest is done, not a question.** An agent that finished its turn and waits
for its next line reports `done`, whatever its hooks call it: Codex's
`agent-turn-complete` and Claude Code's `idle_prompt` notification (sent after
a minute at rest) both do, as Claude Code's `Stop` does. Needs input is kept
for a real question: a permission request, a dialog, the bell. The bell an
agent rings as its turn ends (Codex rings the one Conductor asks it for right
after reporting `done`) is that turn's own: it does not undo the `done` until
the next Enter starts another turn. A crew relies
on this: a handoff or a broadcast is typed only into a member that is not
waiting on a question, and an idle member is not.

**Installed on demand.** The other agents read hooks only from their own
config, and so do the agents above when something other than Conductor starts
them. The **Agents** page's section Reporting to Conductor lists every adapter
with what it reports and whether its hooks are installed, the snippet to
paste, and **Install on this machine** (one install for every agent of the
adapter),
which adds Conductor's hooks to the agent's config in the server user's home,
next to your own settings and hooks and never over them: entries in its hook
lists, a marked block, or a file of Conductor's own. An entry of Conductor's
that names an older binary is rewritten where it is, but only when its program
is named `conductor`: a `conductor-dev` or `conductor.exe` entry is left as it
is. The same from a shell, for whoever runs it, a host included:

```bash
conductor hooks install claude    # one adapter, or: conductor hooks install all
conductor hooks status            # which agents have the hooks, and where
```

`install` prints the files it wrote, and a second run changes nothing. What it
cannot do from a file it leaves to you, and says how: DeepSeek Harness, a
developer preview, is always installed by hand, and a Codex `hooks.json` or a
`SKILL.md` of your own is never overwritten. It prints the snippet only when
the snippet is what is missing, the agent's hooks; a `SKILL.md` of your own
gets its own instruction instead (`conductor skill` prints Conductor's). Both
commands take the hooks, and the conductor binary they run, from `hooks/` in
the data directory `--data-dir DIR` names, by default the one
`conductor serve` uses without `dataDir`: `CONDUCTOR_DATA_DIR`, else
`~/.conductor` (or an older `./conductor.d` while `~/.conductor` holds no
server data); when no server wrote hooks there, or the binary they name is
gone, they say so and use the binary you run; when the hooks there were
written by another version of Conductor than the one you run, or by one too
old to record its version, they warn and go on. They refuse a `hooks/` that is
not yours or not 0700, as
`conductor serve` writes it (so a `conductor.d/hooks` that a checkout made 0755
is refused too, should an older `./conductor.d` still be the data directory),
since its commands would go into your agents' configs. `--home DIR` names
another home directory of yours. A home that belongs to another user is
refused, because what Conductor wrote there would belong to you: install for
that user as that user (`sudo -u <user> conductor hooks install …`). The one
exception is your own home, the one `HOME` names, when you may write it, as in
a container whose home belongs to another uid; it never applies to root, since
under `sudo` `HOME` may still name the invoking user's home.

**Agents without hooks.** Any tool that rings the terminal bell or emits an
OSC 9 / OSC 777 notification is detected with no configuration at all. A
catalog signal of kind `pattern` watches the last line of the screen instead,
as the built-in Cursor CLI entry does for its prompt. Run `conductor notify
--state needs_input --message "approve?"` from a script for anything else;
`--state clear` resets it. A question with a few answers takes them as
`--choices "Postgres|SQLite|Keep both"` (at most 6, each at most 40 bytes):
the session's reply bar, the sidebar's row, the pill and the run page show them as buttons, and
a click sends the choice to the agent as the person's answer (typed as a line
into a session in its terminal, the next message of a chat), so an agent names
the choices in its message first and gets the same words back.

**The Conductor skill.** `conductor skill` prints a `SKILL.md` that teaches an
agent to report on its own: progress (`--event progress --message "4/7
handlers"`), an artifact such as a pull request (`--event artifact --url …`),
a handoff to another crew member (`--event handoff --to …`), a decision it
cannot make (`--state needs_input`) and a question with a few answers
(`--choices "a|b|c"`, answered with one click); and to hand a
piece of work to a crew (`conductor crew`, see
[Agents that form crews](#crews)). Every agent that reads skills gets it
without asking: the first time an agent is launched after the server starts,
the skill is put in that agent's skills directory in the server user's home
(`~/.claude/skills/conductor/` for Claude Code, `~/.codex/skills/conductor/`
for Codex, `~/.gemini/antigravity-cli/skills/conductor/` for the Antigravity
CLI, and `~/.agents/skills/conductor/`, the directory of the Agent Skills
convention, for pi, Goose, Cursor, Copilot, OpenCode, oh-my-pi, Amp and
DeepSeek Harness; aider reads none), one attempt per agent per server start,
and a `SKILL.md` of your own there is never touched (the log says so once).
`agents.installSkill: false` or `CONDUCTOR_AGENT_INSTALL_SKILL=0` turns that
off; installing the hooks (`conductor hooks install`, the Agents page) puts
the skill in place too. The server keeps its copy in
`hooks/skills/conductor/SKILL.md`, and every session names it in
`CONDUCTOR_SKILL`, so an agent with no skills directory can be told to read
`$CONDUCTOR_SKILL` (a crew's member prompt can say so). Its commands run
`"${CONDUCTOR_BIN:-conductor}"`: every session carries `CONDUCTOR_BIN`, the
absolute path of the binary its hooks run, and `CONDUCTOR_AGENT`, the id of
its agent in the catalog, while the manual snippets below assume `conductor`
on the `PATH`.

<details>
<summary>Wiring the hooks by hand</summary>

`conductor hooks install` and the Agents page write these for you, naming the
binary by its absolute path. Written by hand as below, `conductor` must be on
the `PATH` the agent runs its hooks with. A session Conductor launches already
gets Claude Code's hooks through `--settings`: add them to your own settings
for Claude Code started elsewhere.

- Claude Code (`~/.claude/settings.json` or a project's `.claude/settings.json`):

  ```json
  {
    "hooks": {
      "Notification": [{ "hooks": [{ "type": "command", "command": "conductor notify --claude-hook" }] }],
      "Stop": [{ "hooks": [{ "type": "command", "command": "conductor notify --claude-hook" }] }],
      "UserPromptSubmit": [{ "hooks": [{ "type": "command", "command": "conductor notify --claude-hook" }] }]
    }
  }
  ```

- Codex (`~/.codex/config.toml`, above its first `[table]`; set
  `tui.notification_method = "bel"` too for the bell):

  ```toml
  notify = ["conductor", "notify", "--codex"]
  ```

- Every other agent: the snippet of its row on the Agents page, which is also
  its file in `hooks/` in the server's data directory.

</details>

### Webhooks

The server can also pass events on to other services. A webhook in the
config is a URL the server POSTs to for every entry, from any session, of
the event types the webhook lists. The **Alerts** panel shows the webhooks,
read-only, as the **Webhook** switch of each event under **Where each event
goes**.

```json
{
  "webhooks": [
    {
      "url": "https://hooks.example.com/conductor",
      "events": ["needs_input", "exit_nonzero", "artifact", "error"],
      "secret": "a long random string"
    }
  ]
}
```

`events` takes the events' names as Alerts lists them (`needs_input`, `done`, `working`,
`tool_denied`, `progress`, `artifact`, `handoff`, `error`, `exit_nonzero`,
`tool_use`) and the entry types (`attention`, which covers all three
attention states, `status`, `join`, `leave`, `input` and `link`), and
`brakeman_needs_you`, one POST for each background brief of Brakeman's that
holds a decision no earlier one held, in Conductor's own words
(`Brakeman's background brief br-14 holds 1 decision`, with its page's path,
and no session); a webhook that does not list it gets nothing of it.
`exit_nonzero` is a process that exited on its own with a non-zero code,
never one an admin stopped. There are at most 16 webhooks, and a URL is
`http` or `https` of at most 2048 bytes. `CONDUCTOR_WEBHOOKS` takes the same
array as JSON and replaces the config file's.

Each entry is one request, naming its session and carrying the entry as the
live feed streams it, without `state` (an attention entry's state is the
request's `X-Conductor-Event`):

```http
POST /conductor HTTP/1.1
Content-Type: application/json
X-Conductor-Event: needs_input
X-Conductor-Signature: sha256=<hex HMAC-SHA256 of the body, keyed with the secret>

{"sessionId":"…","session":{"id":"…","name":"api-sweep","agentId":"claude"},"entry":{"at":"2026-09-29T12:00:00.123Z","type":"attention","message":"Claude needs your permission to use Bash"}}
```

`X-Conductor-Event` is the event type the webhook listed that the entry is:
an attention entry is the attention state it records, the `status` entry of
a failed process is `exit_nonzero`, and when a webhook lists both, the
feed's name wins. `X-Conductor-Signature` is sent only when the
webhook has a `secret`. Check it against the body as received, before
parsing it:

```go
func signed(body []byte, header, secret string) bool {
	mac := hmac.New(sha256.New, []byte(secret))
	mac.Write(body)
	return hmac.Equal([]byte(header), []byte("sha256="+hex.EncodeToString(mac.Sum(nil))))
}
```

or by hand, with the body saved byte for byte in `body.json`:

```bash
echo "sha256=$(openssl dgst -sha256 -hmac "$SECRET" -r < body.json | cut -d' ' -f1)"
```

Each webhook has a queue of 256 entries, which drops its oldest when it is
full, and delivers them one at a time, so a slow endpoint delays neither the
sessions nor the other webhooks. A delivery is tried once, with 5 seconds to
answer; redirects are not followed, and an answer other than 2xx is logged as
a warning. When the server shuts down it stops the webhooks first, so the
`stopped` statuses of the sessions it stops then are not delivered. User info
in a URL (`https://user:password@host/…`) is sent as `Authorization: Basic`,
as Go's HTTP client does. The Alerts panel shows each webhook by its host.
`GET /api/integrations` returns its URL without its user info, query string and
fragment, and never its secret, but with its path: for a service that puts its
credential in the path (Slack, Discord), an admin reading that route sees it.
Logs name a webhook by its place in the list and its host.

**Private addresses.** A webhook may not point at a loopback, link-local,
private (unique-local in IPv6), shared (CGNAT, `100.64.0.0/10`, where some
clouds keep their metadata service) or unspecified address, nor at a
deprecated IPv4-compatible IPv6 address (`::a.b.c.d`); an IPv6 address that
carries an IPv4 address counts as the IPv4 address it reaches: NAT64
(`64:ff9b::/96`, or a /96 in `64:ff9b:1::/48`), 6to4 (`2002::/16`), Teredo
(`2001::/32`, its server and its client) and SIIT (`::ffff:0:a.b.c.d`). An
address of `64:ff9b:1::/48` is read as a /96; one in the form a shorter NAT64
prefix gives (u octet zero and the last three bytes zero), or with a non-zero
u octet, is refused; `allowPrivate` sends to it. That keeps webhooks away from
the services of the server's machine and network that are not published; it
does not refuse the server's own public address. At startup the server looks
up the webhooks' hosts, all at once and for at most 2 seconds, and refuses to
start when one resolves to such an address; a host that does not resolve in
time is only logged as a warning, since DNS may be down while the server
starts. Before every connection it looks the host up again and connects only
to the addresses that pass, trying the next one when an address does not
answer (and the other address family in parallel), so a name pointed at a
private address later (DNS rebinding) reaches nothing; it never goes through
a proxy.
`"allowPrivate": true` lifts the rule for one webhook, for an endpoint on
your own network.

## Crews

A crew is a saved team of agents; launching one starts a **run**, with a
session for each member as it starts. Build crews on the **Crews** page (**G**
then **C**): a name, a shared goal, a working directory, and up to 12 members.
Each member has a name, an agent from the catalog, optional extra arguments (for
agents that take them), a role prompt and a start condition. The goal reaches the role prompts
as `$GOAL` (or `${GOAL}`), which is replaced by the goal before the prompt is
typed. Crews are saved one file each, `crews/<id>.json` in the data directory
(a `crews.json` from an earlier version is split up at the first start), and run
on the server only for now (members are ordinary server sessions, under
`allowedRoots`); the **My machine** option is disabled.

The working-directory field completes as you type: the server lists the
directories under its allowed roots, at most 50 at a time (hidden ones once
you type the dot), and marks git repositories: "git" for one with a commit,
which a crew with worktrees needs, "git, no commit" for one without. Enter
keeps what you typed; to take an entry, move to it with the arrow keys or the
pointer and press Enter, or click it. A path outside the roots shows which
roots there are. The editor says under the field whether
the crew could launch there with worktrees; the launch itself still decides
(`409 not_a_repo`). The Launch dialog's working directory completes the same
way. A crew whose member's agent is not installed on the server is refused at
launch (`invalid_crew`, naming the member).

**Example crews.** `conductor serve --examples` (or `CONDUCTOR_EXAMPLES` set to
`1` or `true`) adds five example crews the first time: `example-todo-app` (a
lead that plans, two builders after it, a tester after the second builder),
`example-todo-app-tasks` (the same app run by Yardmaster's tasks:
see below), `example-test-fixer`, `example-docs-writer` and
`example-dependency-upgrade`, each using Claude Code and Codex, the server's
default working directory and a worktree per member. They are ordinary crews once saved: edit or delete them
freely. A crew whose id has a file is never touched, so edits survive the
flag, and a deleted example comes back on the next `--examples`. The empty
**Crews** page offers **Load the examples**, which does the same
(`POST /api/crews/examples`). A worktree starts from the checkout's `HEAD`, so
what an earlier member wrote is on its branch only: a member that starts after
another begins by merging that member's branch (`crew/$CONDUCTOR_RUN/<member>`,
the run's id being in its environment), and the todo app's tester merges the
lead's and the second builder's, then waits for the first builder's and merges
that too. The todo app writes files in its working directory, so point it at a
new, empty folder, not at a real project: launched there, Conductor makes the
folder's first commit.

**Example: todo app, with tasks** is the way to see Yardmaster, Conductor's
agent harness, at work. It builds the same app (in Python, with its standard
library only, so each check is a fixed command with nothing to install) as
five tasks instead of start rules: `plan` (the lead writes PLAN.md, checked by
`test -s PLAN.md`), then `core` and `cli` at once, each from the plan's result
and checked by `python3 -m unittest discover -s tests -t .`, then `tests`,
which needs both (its worktree starts at core's result and merges cli's) and
runs the whole suite, then `review`, which approves or sends `tests` back with
findings. Loading the examples again adds it for anyone who loaded them before
it existed. Point it at a new, empty folder, launch it, and
the run page's **Tasks** tab shows each task wait, run, get checked and pass
or go back.

A member starts `immediately` at launch, `after <member>` once that member,
with its own prompt typed, first reports it is done (idle), or `manual`, when
you press **Start now** on its tile. Claude Code, Codex and Antigravity are
given their role prompt as they start and begin by themselves: Conductor writes
it to a file in the member's folder (`.conductor/<run>/brief-<member>.md`, kept
out of git) and launches the agent with one line that names the file. Any other
agent's role prompt is typed into its terminal as one line (line breaks and
tabs become spaces, as in a handoff or a broadcast; the crew keeps the prompt
as you wrote it) once the agent is ready
for it: it reports that it waits for input or is done, or, at least two
seconds after the start, its output has been quiet for a second. An agent that
only animates a spinner in its window title counts as quiet, and one between
two screens of its start (Claude Code turns bracketed paste off while it
loads) is waited for. Conductor types the prompt as a terminal pastes text:
the text, as a bracketed paste when the agent asks for one, then Enter on its
own 250 ms later, so that Codex (which reads a fast burst of keys with Enter
in it as a paste) and Claude Code (which collapses a long one) both run it;
handoffs, broadcasts and the reply bars go in the same way. Claude Code reports
taking a prompt: when it has not within 3 seconds, Enter is pressed once more
and the run's log says so. A question that comes up in the 250 ms before the
Enter keeps the Enter back: the text waits in the agent's input, nothing is
typed twice, and the run's log tells you to press Enter once you have answered. For Claude Code
and Codex, whose trust question Conductor watches for on the screen, the pause
lasts until the screen has been quiet long enough for the watcher to have looked
at what was drawn since the text (at most two seconds more), so a trust
question drawn in that moment holds the Enter back too.
After 60 seconds the prompt is typed anyway and the run's log says so, except
while a trust question shows (see below). Every member's process sees
`CONDUCTOR_CREW` (the crew's id), `CONDUCTOR_RUN` (the run's id),
`CONDUCTOR_MEMBER` (its name) and `GOAL`, next to the usual
`CONDUCTOR_SESSION_ID` and notify variables.

**Trust the repository once.** Claude Code and Codex ask whether to trust a
folder the first time they start in it, and a worktree of a repository they
trust asks nothing. With yolo on Conductor sees to it, and nobody is asked.
Without, before a crew's first run in a repository, including the fresh one the
todo-app example wants, open `claude` and `codex` there once and accept. A
member that meets the question anyway is held, never
typed into: its tile and the sidebar show that it needs you, with the
question's words, the run's log says so once, and its prompt waits until
you answer it in its terminal with Enter (an arrow key that moves the
selection does not count as an answer). Antigravity asks for every folder by
itself, a worktree of a trusted repository too, and Conductor does not notice
it asking: look at its terminal when its member does not begin. With yolo on,
Codex and Antigravity are trusted for that launch alone, and nothing is saved:
Codex through `-c projects={…}` naming the repository, Antigravity through
`--settings` naming the folder it starts in, unless your own arguments hold a
`--settings` (it reads one alone: yours stays, and it asks). Claude Code has no
such option. Conductor marks the repository trusted in its settings
(`.claude.json`) before it starts, as its own question's Yes does, so it stays
trusted when you open Claude Code there yourself. Your home folder is left out:
its trust would cover every folder below it that is no repository, so Claude
Code asks there.

The question's answers are choices wherever the prompt shows: the session
page's reply bar, the sidebar's row, the Yard's card and the chat, from the
agent's `trustAnswers` in the catalog (the label and the keys that pick it,
the trusting answer first). The keys matter: Claude Code highlights "No,
exit", so a plain Enter there ends the session, and its trusting answer is
Down then Enter; Codex highlights the trusting answer. Typed text is refused
while the question shows ("the agent asks whether to trust the folder…"),
since its Enter would pick whatever the dialog highlights.

Codex asks a second startup question when its hooks are new or changed
(Codex 0.161 runs hooks only once trusted): "Hooks need review", with Review
hooks highlighted. Conductor holds it the same way: a crew member waits,
typed text is refused, and the choices are **Trust all and continue** and
**Continue without trusting**. Two more are held too, seen when Codex runs
beside a newer Codex background server: "Background server has incompatible
feature settings" (**Run without the daemon this time**, or **Cancel**, which
ends Codex) and "Update available 0.161.0 → 0.162.1" (**Skip this update**,
or **Skip until next version**); an Enter typed there would have cancelled
Codex or run `npm install -g` to update it. An agent's further startup
questions are its `questions` in the catalog, each a `prompt`, its `answers`
and, when the words to show are not the ones that find it, its `words`.

Codex also asks during its work, before a command it would run outside its
sandbox: "Would you like to run the following command?" with the command and
**Yes, proceed**, **Yes, and don't ask again** and **No, tell Codex what to
do differently**. Conductor reads that dialog off the screen for the
session's whole life, whatever Codex's hooks file holds and whether anyone
watches: the member is in Needs you with the question, the command and the
three choices, each of which types its own key (`y`, `p`, Esc); typed text
is refused while it shows, since its letters are the dialog's keys and its
Enter would approve. A catalog question marked `anytime` is held this way.
Its form asking to allow a tool of an MCP server ("Allow the conductor MCP
server to run tool "guide"?", Conductor's own tools in a session as much as
your own servers') is held the same way: the session needs you with the
form's message and its own choices (**Allow**, **Allow for this session**,
**Always allow** and **Cancel**, or Allow and Cancel alone): Allow and the
two that remember it type their number, and the two that remember it have
no number key and are never offered first (Always allow remembers the
approval for later tool calls). Cancel types Esc: Codex cancels the call
and closes the form together with every form it had waiting behind it, a
server's own among them; they are not asked again, and their calls keep
waiting, as when you press Esc in the terminal. The four choices are
offered in a terminal at least 53 columns wide (Allow and Cancel alone at
40 too). Narrower, as a phone's 40 columns, on a screen that does not
plainly show the one form, and on a session hosted by an earlier
release's `conductor host` (or published to a switchyard),
Conductor offers no choices: you answer the form in the terminal (Codex
0.167 and later say they wait on a permission, and the session needs you
with no choices; with 0.163 it reads as working). The same form shown
again right after you answered it is held as answered: no page shows a
question for it and the inbox does not list it; you answer it in the
terminal.
Claude Code's dialogs during the work are held the same way, their choices
read off the dialog each time it shows (the catalog's `answersFromScreen`),
since they change with the tool, the permission mode and the release.

**Worktrees.** With isolation set to *Git worktree per agent*, the working
directory must be in a git repository that has a commit (otherwise the launch
answers `not_a_repo`), and `git` must be on the server's `PATH` (otherwise it
answers `launch_failed`: git is not installed on the server). Each member gets its own checkout and branch:

```
git worktree add --no-checkout -b crew/<run>/<member> <cwd>/.conductor/worktrees/<run>/<member> HEAD
git -C <cwd>/.conductor/worktrees/<run>/<member> reset --hard
```

Conductor runs it, as every git it runs, without the programs the
repository's configuration names: no hook (no `post-checkout`) and no
clean or smudge filter, your global configuration's included, so a file a
filter stores differently comes out as the repository stores it (a Git LFS
file as its pointer, until `git lfs checkout` in the worktree). The
run's id is the crew's id and eight hex digits. A crew whose `cwd` is
below the top of the repository starts in the same subdirectory of its
worktree. The first worktree adds a `.conductor/` line to the repository's
`.git/info/exclude`, so the worktrees stay out of `git status` without touching
a tracked file. A crew that works through tasks cleans up after itself: once
its run is finished and its work is merged, its worktrees are removed, but for
one that holds anything that is not merged. Conductor deletes no other
worktree, not when a run stops and not when the crew is deleted, and never a
branch: remove those yourself with `git worktree remove` and `git branch -d`
once you have merged what you want. With
*Shared working directory* every member works in the same directory.

**Two nouns.** A *crew* is a saved plan: members, agents, first prompts, who
waits for whom. A *run* is one launch of it: live sessions, branches, a log.
The Crews page (`/crews`) shows the runs going now above the saved crews; a
saved crew's page (`/crews/<id>`) has its **Setup** and its **Runs**, and
says when a run of it is live; a run's page (`/runs/<id>`) is named by its
crew and its start ("users api · run started 08:31") with its short id, or by
the name it was given at launch (the arrow beside **Launch run**, or
`conductor up <crew> --name`), which a resume keeps.

**The run page.** `/runs/<id>` shows a live tile for every member, with its
branch and a diff count (`+12 −3`), a feed of the members' events and the run's
own log, and how many members need input. A tile is the member's terminal at
the tile's size, as on the Yard: click into it and type; its expand button, or
a double-click on its header, opens the session's page. The diff counts the
lines of tracked files the member's worktree adds and removes against the
commit it began from, committed or not; untracked files are not counted, and
the numbers are read again when the run changes, at most every 10 seconds. The
page follows the run through the event stream and polls nothing. Each tile
says its member's state in the Crews pages' words at its foot (**Working**,
**Idle**, **Needs you**, **Finished**, **Failed (exit 1)**, **Stopped**); a
member that has not started yet shows its state's word ("Waiting to start",
with "after lead" or "by hand"), a pending one offers **Start now**, and an
ended one **Resume** (see [Resume and relaunch](#resume-and-relaunch)). A
member a stop cut off, or the server's end, reads "Stopped"; "Failed" is kept
for a member that ended with an error of its own or whose agent exited with a
code other than 0. A tile whose member asks a question with choices shows them
under its terminal, and a press answers it there. The header has **Add agent**
(a member joins the run, not the saved crew), **Share** and **Stop**; stopping
ends every session and leaves the worktrees, and a stopped run offers **Resume
as new run**. A run that ended with nothing left for a person offers neither
**Pause** nor **Stop**.

- **Message the crew.** The bar under the tiles reads "Message to" with a chip
  for each member. Everyone who can get a line is ticked, and one that starts
  later, or is answered, joins while "All" is on; press a chip to leave that
  member out (then nobody joins by themselves until you press "All"). A member
  waiting on a question reads "· answer it first" and cannot be ticked, so a
  line never answers it by accident; one that ended, is starting or has not
  started says so. Double-click a chip to write to that member alone; press a
  waiting member's chip to see its question; while you write, the tiles that
  will get the line are ringed. Type one line and it goes into the ticked
  members at once; one where a question comes up in the 250 ms before its Enter
  keeps the line in its input without Enter. The toast names who got the line
  and who was skipped, and why. Each line is recorded as an input in the
  member's activity under your display name, or the server's user when you
  have not set one. A line everyone got is confirmed in the bar itself; a
  toast opens only when someone was skipped, or nothing was sent. The field
  counts a long line's bytes from 3,072, up to the bound of 4,096.
- **Share** creates a run link with the **View** or **Control** role. It
  grants that role on the session of every member of the run, members added
  later included, and on no other session; the join page lists the members.
  With a **Control** link their tiles take keys as the run page's do; with a
  **View** link each tile shows the member's whole screen scaled to fit, and
  never resizes the session.
  Revoking it disconnects everyone who came in through it. A crew saved with
  **Create a view link (8h)** gets a view-only link, labelled `launch`, when it
  is launched. Its URL is shown once on the run page and printed by `conductor
  up`; nothing shows it again. Whoever joins through a link has **Leave** in
  the page's header: the terminals go, the card comes back, and the link
  still joins.

**The Crews page.** `/crews` opens on **Running now**: one card per run
going now, named by its crew and its start, with its state (**Running** or
**Needs you**) and its counts ("1 working · 1 idle · 1 needs you"), then each
member on a line: its name, whom it waits for ("after driver", "by hand"), the
task it is on, and its state's word beside its mark (**Working**, **Idle**,
**Needs you**, **Waiting to start**, **Finished**, **Failed**, **Stopped**).
A member that asks a question has its words under the lines, and its choices
as buttons that answer it there, through the run chat's own path; a question
without choices keeps **Answer**, which opens the member's session. Then when
it started and how long it has gone, **Stop** and **Open run**. A run launched
from here is said at the top of the page ("Started Docs sweep", with **Open
run**) and is under Running now at once. Below, **Saved crews** is a table of
plans: the name (the way into the crew) and goal, its members ("5 members ·
Claude Code, Codex CLI, Shell"), its last run (its state's word with its
mark, when it started and how long it took; "Never run"), and **Launch run**.
A run's state is one of **Running**, **Needs you**, **Succeeded**, **Failed**
and **Stopped**, the same word on every Crews screen: a run whose task failed,
or whose member's agent exited with a code other than 0, reads **Failed**
everywhere; a run the server's end stopped reads **Stopped**, with the server's
words beside it, and a paused run keeps **Running** with "Paused" and its reason
beside it. Times of day are 24-hour ("19:28") on every
Crews screen and in the sidebar.

**A saved crew's page.** `/crews/<id>` has the crew's name in its header,
**Duplicate**, a menu with **Delete crew**, and **Launch run**. A banner says
when a run of it is live ("started 08:31 · 3 running · review needs you · docs
waits for Start now") and leads to it. **Setup** holds one labelled control
for each thing a crew is set to: **Name**; **Goal** (a prompt can use it as
`$GOAL`); **Folder** (with the folder's git state and a folder button that
browses the allowed roots); **Workspace** (one folder for everyone, or a copy
for each member, a git worktree); **How members start** (by their start
rules, or by tasks); and, folded under **More options** with a line saying
what each is now, **After launch** (stay on this page, or open the run),
**Permission prompts** (the server's default, ask, or skip) and **View link**.
Then the members as a table (name, agent, first prompt, when it starts:
**At launch**, **After lead is done**, **When you press Start**, and under
each its **Account** and **Model**, empty for the agent's choice; a row's
menu adds extra arguments, moves or removes it; on a phone each member is a
card with every control labelled) or as the graph of their start rules. A
sentence beside the heading reads the start order ("lead → core → tests
start in a chain; docs waits for you; review starts at once"). An edit gets
an **Unsaved changes** bar at the bottom naming what changed, with
**Discard** and **Save**; a crew that cannot be saved says why beside the
field it is about and beside **Save** (no name, a name another crew has, a
member's name twice or with characters it may not have); while a run is
live it says the run keeps the version it launched with. A crew not saved
yet is drafted at `/crews/new`, its **Name** field focused. A crew not saved,
or one with edits ("Unsaved changes" beside the button), has **Save and
launch** where **Launch run** was: it saves, then opens the launch sheet.

**The launch sheet.** Every launch of a crew asks first: a short table, a
row a member (member, agent, model, account), the run's permission prompts
in one line, and **Launch**. Above the table it notes only what of a
member's usage needs you before this launch (a window near its limit, a
limit reached, an agent signed out or not installed), saying what it means
for this run; **Details** holds the rest: the sessions the launch starts on
each login and each member's usage panel.

**Runs.** The crew's **Runs** tab says in a sentence how its last run went
and how long its runs usually take ("The last run failed after 3 min; runs of
this crew usually take 6 min"); from five runs it charts the last twelve as
bars (minutes, with the median, how many needed an answer and how many
failed). It lists every run, newest first, the live ones and the records of
those that ended: the run's own name, else "Run of today 19:28", its state
(**Running**, **Needs you**, **Succeeded**, **Failed**: a task failed, or a
member ended with an error of its own, whether the run was then stopped or
not; **Stopped**), its members by name with their state's word, how long it
took in words ("20 min so far", "3 min"), a note (who asks a question, what
failed, how many a stop cut off, what changed as `+412 −58 on 5 branches`),
**Stop** and **Open** while it goes, **Resume as new run** and **Open** after,
and its short id at the row's end. Chips above the table filter the rows by
state (All, Running, Succeeded, Failed, Stopped, each with its count) and a select by when they started (today, 7 or
30 days, all time); the browser keeps the choice. A member that reports it is done keeps its run running, for a done agent is
idle, not gone. The pages follow the runs through the event stream, as the
run page and the sidebar do. A crew's **Permission prompts** setting (the
server's default, ask or skip: its yolo, see [Yolo](#yolo)) is fixed on the run when it is launched, so
every member, one started or added later included, follows it.

**The graph.** The run page has a **Graph** tab beside the tile grid: one
node per member (agent, name, status dot, a needs-input badge, branch and
diff, Start now or Resume where they apply), solid edges labelled "when done"
for "starts after X is done" and dashed, moving edges for the handoffs delivered in this run,
with a count and the last message on hover. Roots sit on the left (or on top:
the direction and the handoff switch are remembered by the browser), a click
selects, a double click or Enter opens the member's session. A managed run's
graph has a **Tasks | Members** switch and shows the tasks unless switched:
one node per task (kind, id, state, member, attempt, what it does now, Open)
in columns by what it needs, with a dotted `needs` edge from each task to the
tasks that need its result. The crew editor
has the same graph as a second mode of the members section: drag from a
member's right handle to another's left and that one starts after it; the ×
on an edge removes the rule (the member starts at launch); a node's menu
sets a rule by hand or removes the member, and a member started by hand is
drawn dashed. A member waits for at most one
other, so a second parent, a self edge and a cycle are refused with a word
on why. On a phone the graph is a list indented by depth with the same
badges.

**The tasks.** Yardmaster, Conductor's agent harness, runs a crew with tasks
as a managed run (see [Crews](#crews)); its run page has a **Tasks** tab first: one row per task with its state,
kind, member, attempt, what it does in words (what it waits for, which
attempt runs or is checked, how it ended, why a ready task does not start),
its result commit and its actions: **Open** the attempt's session, **Retry** a
failed or cancelled task (one more attempt), **Accept anyway** a failed task's
last submitted commit as its result (asked first), **Cancel** a task (asked
first), **Copy branch**. A row opens the task: its result (summary, issues, a
review's findings) and every attempt with where it started, what it submitted
and what failed it. An attempt after a failed check starts at the result that
failed, its task file naming the check's receipt with the end of its output,
and the whole log beside it (`.conductor/previous/check-<id>.log`). The
header says `3/7 tasks`, `1 failed`, `2 running`, `1 checking` and `paused`,
and **Pause** holds scheduling (attempts in flight go on, no task starts)
until **Resume**. Every one of these is a
command with a receipt: the browser mints an id, a reply lost to the network
is asked for once more with the same id and answered as the first, and a
refusal says why. The palette lists the tasks under the page's group, each
with the same actions. A managed run outlives the server: started again on
the same data, the server concludes what was left open, the run reads as
interrupted, and **Continue** (the resume route) makes a new run that keeps
every result that stood, verifies again a result that was being checked,
takes up the rest, and leaves an attempt whose launch was never known for a
person to retry. The members pass each other what the next task needs to
know beyond a result as messages, typed into the recipient's session once it
has its task and read from its inbox; a member that something stops says so
(the task shows as blocked, and the session asks the people watching); and a
member saves checkpoints as it goes, so an attempt that ends without a
result, or a continuation, starts from the last one rather than from
scratch.

**The timeline and the charts.** A **Timeline** tab beside the graph draws
one bar per member from its start to its end or now, amber where its session
waited for input (the feed's attention entries), a mark with a line to the
other member's row for each handoff, and the run's stopped line; a hover
reads the exact times; the names' column is as wide as the longest name, up to
a cap, and a longer name is cut at its end. Runs that end (stopped or finished) are recorded as
`runs/<id>.json` in the data directory (the run as the API answers it, never
a terminal's contents; at most 500 kept) and read back after a restart, so
a crew's Runs tab lists them and, once there are five, charts the last
twelve as bars (minutes, coloured by outcome, an amber edge when someone had
to answer), and the Crews table says the last one beside each crew.
History's feed draws the last hour's events per minute (what needs
you, handoffs, errors, the rest) once two are in it, and the Yard's header shows its sessions by attention state as a slim
stacked bar from two sessions on. Nothing is charted with fewer than two points.

**Handoffs.** A member passes work to another with an event, which the
[Conductor skill](#events-and-hooks) teaches the agent to send:

```bash
"${CONDUCTOR_BIN:-conductor}" notify --event handoff --to tests --message "/v1/users is ready"
```

Conductor types `Handoff from core: /v1/users is ready` into the member named
by `--to`, on one line and as a prompt is typed (the text, then Enter on its
own), as soon as that member is running and not waiting on a prompt; a
question that comes up before the Enter keeps the line in its input without
Enter, noted in the run's log. Claude Code, Codex and Antigravity are typed a
short line that names a file with the message in it, `Handoff from core: read
.conductor/<run>/1.md`, and Enter is pressed only where the agent's own prompt
shows that line and nothing else: while the member shows a question, or you are
typing in its terminal, nothing is sent for you and the message comes after.
Up to 10 handoffs wait for a member; past that the oldest is dropped.
A handoff to a name that is not in the run, or to a member that has not
started, is noted in the run's log and
nothing else happens.

**From a shell.**

```bash
conductor crews                        # one line per saved crew: id, name, members
conductor crews --ids                  # the ids only, one per line (for shell completion)
conductor up <crew-id> [--name N] [--open]  # launch a crew (named, with --name); prints the run, its URL and its view link
conductor up --resume <run-id> [--open]     # resume a stopped run as a new run; prints the new run and its URL
```

Both talk to the server at `--server` (env `CONDUCTOR_SERVER`, default
`http://localhost:8080`) with the workbench token from `--token` (env
`CONDUCTOR_WORKBENCH_TOKEN`). A plain `http://` server on another machine
is refused before any request unless `--insecure` says to go ahead (the
token would travel to it in the clear); one on this machine needs nothing.
`--open` opens the run's page in your browser.
`conductor up` prints the run, the URL of its page and, for a crew set to create
a view link, that link on a third line, `view <url>`.

**MCP tools.** For agents that take an MCP server at launch, Claude Code
(`--mcp-config`) and Codex (`-c mcp_servers.conductor.…`), every launch
registers `conductor mcp`, a stdio server with the skill's commands as tools:
`report`, `set_state`, `ask` (with choices), `form_crew`, `add_member`,
`run_status`, `link`, for a member of a managed run `task_context`,
`task_result`, `message_send`, `inbox_read`, `inbox_ack`, `task_blocked`,
`task_checkpoint`, `task_app` and `task_job` (`conductor task context|result|send|inbox|
ack|blocked|checkpoint|app|job` on the command line), and for a member of a run linked to a
Dispatch ticket `ticket_read` and `ticket_comment` (`conductor task ticket`,
see [Dispatch](#dispatch)); outside a session the tools say so and do
nothing.
`agents.mcp: false` (`CONDUCTOR_AGENT_MCP=0`) turns the registration off.
The server's launches register it; `conductor host` does not yet, and the
other agents get the skill's commands alone.

**Agents that form crews.** An agent running in a Conductor session can hand a
piece of work to a crew, from inside its session, with no workbench token: the
session's own token (the one `conductor notify` uses) is accepted on four routes
scoped to that session, on by default (`agents.selfService: false` or
`CONDUCTOR_AGENT_SELF_SERVICE=0` turns them off). The skill teaches the agent
to write a `crew.json` and run:

```bash
"${CONDUCTOR_BIN:-conductor}" crew create crew.json                      # the work as a ticket, its plan waiting for you
"${CONDUCTOR_BIN:-conductor}" crew add member.json                       # one more member of this session's run (a run without tasks)
"${CONDUCTOR_BIN:-conductor}" crew status                                # the run and its members
"${CONDUCTOR_BIN:-conductor}" crew link --ttl 2h --label "for the PR"    # a view-only link to this session
```

`crew.json` says what the work is: `title`, `wanted` and `doneLines` (what done
means, each line something a person can try), and `builder` and `checker` only to
choose the agents; `-` reads stdin. It becomes a ticket in the folder's project,
which is made when there is none, with a plan of a builder and a checker. Every
page of the workbench offers it with **Open**: approve the plan and press
**Start**, or withdraw it. Nothing starts before that. The crew starts from the
commit the session's folder is at, with the session's yolo setting. The session
is not a member: one short line in it says when the plan is approved or declined
and when the run ends, and names a file to read. A `crew.json` of the form
before (members without tasks) is answered with what to send instead; saved
crews without tasks run as they did. Links are view-only and last a day at most.
Bounds: 2 crews per session per hour, 5 links per session per day, the crew
limits below; a hosted session cannot form a crew (its directory is not on the
server). Outside a session the commands exit 0 silently (`--quiet=false` says
why), as `conductor notify` does.

Limits:

- No limit on the number of crews (the Crews page and `conductor crews` page
  through them); 12 members a crew, and a run takes no more than that.
- Name 60 characters, goal 2000, role prompt 4000; with the goal in it a prompt
  is at most 32756 bytes, what one write carries with the paste markers around
  it.
- 32 extra arguments a member, 8 KiB in all; 1 MiB for a whole crew as its file;
  request bodies of 2 MiB on the crew routes.
- A broadcast line is at most 4096 bytes.
- 10 handoffs waiting for a member; 200 entries in a run's log; 100 links for a
  run.
- Runs live in memory: the server keeps up to 100, and a restart forgets them
  (the worktrees stay); the records of runs that ended survive, 500 at most.
  Saved crews survive.

## Dispatch

Dispatch is Conductor's own work tracking: projects, and tickets with keys
that never change (`CND-12`), their acceptance criteria, owner, discussion and
history, in the server's data directory (see `docs/protocol.md`, Dispatch). A
ticket links to the managed run working on it, and the run's members read it.
It is the tracker, not the engine: what Yardmaster does to a run's tasks is
scheduling (Pause scheduling on a run page). Everything here is the workbench
token's; a share link sees no ticket, and a switchyard keeps none. The store is
`dispatch/dispatch.sqlite` and the attachments' files beside it in
`dispatch/attachments/`, so a copy of the data directory taken with the server
stopped is a backup of it, and copying it back restores it.

**The pages.** **Dispatch** is a tile in the sidebar's foot after Crews (under
More on a phone), **G D** from any page (**Alt+D** in a terminal). It lists the
projects with their open and done tickets; **New project** takes a key (two
to six capitals and digits, a capital first: `CND`), a name, a repository
folder, the tracker (Dispatch's own, or an external one named by its URL,
whose tickets are made by hand with a reference) and the close policy. A
project's page shows its description (edited in place) and its tickets three
ways, **List** (pages of 200, sorted
on the server), **Board** (a column per status: Backlog, Ready, In progress,
In review, Done, Cancelled) and **Roadmap** (Now, Next, Later and a folded Not
planned, with the project's milestones and how many of the tickets shown are
done beside them); a card moves by drag and drop or by **←** **→**. The filter
bar (words to search, status, priority, labels, owner, assignees, milestone,
horizon, blocked, and the sort) is the link's, so a link names what it shows
(`/dispatch/CND?status=in_progress&label=api&q=cache`). **Save** keeps the
filter, sort and view as a chip for this project or for every project; a
chip's menu renames or deletes it. **Settings** on the project's page holds
the close policy and the labels (twelve colours) and milestones (a target
date, open or closed). A search is words, never syntax: every word must be in
the ticket's key, title, description, criteria or one of its comments, the
last one as a prefix.

A ticket's page is `/dispatch/CND/12`: its title, the description and the
acceptance criteria as Markdown with a preview (a `![…](attachment:<id>)`
shows an attached image), the status, priority and horizon, the **owner**
(the one accountable person) apart from the **assignees** (people or the
catalog's agents), labels, milestone, parent and children, what it blocks and
what blocks it (Blocked while a blocker is open), relates-to, attachments (16
MiB each, 50 a ticket; PNG, JPEG, GIF and WebP shown, everything else a
download), comments, delivery and external links, the managed runs linked to it, and its history
field by field. A name typed for an owner or an assignee joins the people
directory; people are names until Conductor has accounts. Delete keeps the
key and every reference to the ticket, shown as deleted, and **Undelete** on
its page brings it back with every reference, but for a run another ticket
was linked to meanwhile: that run link is removed, since a run belongs to
one live ticket.

**Closing.** The card "To close: the owner's acceptance · a delivery link"
says what the project's policy asks and which is met, and, unmet, why
("accepted for Alice; the owner is now Bob", "accepted before the criteria
changed"). **Accept for Alice** records the acceptance for the owner and
against the criteria as they stand; no status implies it. A delivery link is
the merged pull request's or the release's URL, added by hand; the link form's
**The candidate it delivers** (none until picked) names one of the ticket's
runs' results, and the link keeps that candidate's check receipts as they
stood ("Verified: build#2 passed 2 checks", or what failed). A policy may ask
for **a verified delivery**: a delivery naming a candidate whose checks all
passed on its commit; a candidate with no check, or one accepted anyway, is
not verified. **Close as
done**, a drop on Done or `s` to Done is refused in those words until the
policy is met; any other status is free. A new Dispatch project asks for the
owner's acceptance, an external one for nothing.

**Plan.** Below the criteria, **Propose a plan** makes a plan revision of the
ticket (shown as `r1`, `r2`): a saved crew with tasks taken whole as it is
now (its members with their agents and arguments, each agent's command as the
catalog resolves it, its tasks with their member, kind, needs and checks, its
project manifest, and the yolo choice, said plainly), the commit it starts
from (`HEAD` unless another is named), source references checked at that
commit (`internal/api/auth.go:40-60=the loop`), the attachments and comments
to hand over, constraints, the decisions a person will make (recorded and
shown; nothing holds work on them yet) and a note. A revision never changes:
**Revise** makes the next one from it. **Approve**, with a note, is the
operator's, and supersedes the revision approved before. The section says
when an approval no longer holds: after an edit of the title, description or
criteria **Approve again**; after a comment it hands over is edited or an
agent's catalog entry changes, **Revise**. When the crew was edited since, it
says so and the approval still holds: a launch runs the revision's crew as it
was, and **Revise** takes the crew as it is now. An edit of anything else
(status, labels, a new comment) leaves it holding.

**Launching.** **Launch from r2** asks first (the revision, its commit, the
yolo choice, the run's label, `CND-12 Fix the login loop` unless changed),
then starts a managed run at the revision's commit with its crew, and says
why when it cannot: no approved revision, an approval that no longer holds,
the ticket closed, the project archived, managed runs off or no ledger. The
launch is recorded before the run starts, so a reply lost to the network and
sent again answers the same run, never a second one. Every attempt of the run,
a retry or a continuation after a restart included, is handed the ticket as
it stood at the launch beside its task files: `.conductor/ticket.md`,
`.conductor/package.json` and the attachments in `.conductor/attachments/`
(under names of their own, `01-spec.png`). An edit of the ticket after the
launch changes nothing of the run, and each attempt starts only the agent the
revision approved: one whose catalog entry changed since fails at once,
uncounted, and pauses the run with why.

**Runs.** A ticket's page lists every launch (its plan revision, its state,
why one failed), its run and the run's continuations, and the runs linked
to it by hand, newest first, **Show older** for the rest. Each run shows its
state, its tasks counted with the run page's own Tasks rows, its blockers and
the questions its members wait on, each with **Open** on the member's
session. Under it its **candidates**: each task's submitted results, newest
first, with the commit (Copy), whether it is the task's result now, withdrawn
or accepted anyway, and its check receipts as chips (passed, failed with its
exit, timed out, interrupted) with where each ran; a review shows its verdict
and its findings counted, their text read when opened, and the repairs say
which attempt followed a failed check or a review's findings. A receipt opens
in full (the argv, the commit, exit, duration, `stable`) with its log, whose
SHA-256 as served is shown beside the one the ledger recorded. A run whose
ticket changed after its launch says so ("The ticket changed after this run
launched: the description; 2 comments since") with the history between, and
offers **Revise** and **Launch a follow-up**, never an update of the run. The
run page's header says "Launched from CND-12 · plan r2" and opens the ticket.
A run is linked by hand from the form (picked or named by its id): one
ticket a run and its continuations, and a run launched from a ticket is that
ticket's already.

**Review.** Each standing candidate under Runs offers **Review** (with the
open findings of its task counted), and the run page's task panel the same
for a run a ticket holds: the ticket's **Review view**
(`/dispatch/CND/12?view=review&candidate=…`). It shows the acceptance
criteria as the run was launched with them and as they are now, the plan
revision and the task's expected checks; a picker of the candidates with how
each came to be ("attempt 3 of build, the repair of review 1a2b3c4 by Nate on
attempt 2", "after check test failed on attempt 1", "checked again"); the
candidate's diff against the run's base, where the attempt started or
another result of the task, file by file in Monaco. Select lines on either
side and **Add a note** (or Ctrl+Shift+M; on a phone, **Note on lines** with
the lines typed), note a whole file or the candidate as a whole: the notes
gather in a draft kept on this device, and **Send review** sends them as one
batch, **Request changes** (asked first: Yardmaster reopens the task at this
candidate, its next attempt reads the notes in its task file), **Comment** or
**Approve** (recorded, changing nothing). A sent review says that it was
recorded, then that Yardmaster applied it (the run, the attempt that takes
it up) or refused it and why, with **Request again**. **Findings** lists
every finding of the task's reviews across its candidates, open first, where
its lines are on the candidate shown (same lines, moved: now 41–44, the
lines changed, the file is gone, renamed), what the repair attempt said it
addressed (its claim, never the resolution), and **Resolved**, **Still
open** and **Withdraw** with an optional note, made against a later
candidate; only a mark changes a finding's state. The open ones located on
the candidate shown are marked in the diff's margin at their lines there and
counted beside their files. On a failed receipt
**Prepare a repair** shows the tested commit, the receipt, the last of its
output, the log's hash, the attempt before, the criteria and the class the
server worked out (code defect, infrastructure failure, possibly flaky,
cancelled, evidence unavailable), which you may change; **Check again**
(the same commit checked again, as an attempt of its own) when Yardmaster
would take it, first for a machine's failure, else why not ("continue run
A first"); **Add to the draft** makes it a note of the review. The ticket's
decisions and delivery follow. Nothing merges, pushes, delivers or closes
by itself.

**Decisions and people.** **Decisions** lists the approvals with their notes,
the acceptance, the results accepted anyway, and the approved revision's
decisions a person makes; **People** the owner, the assignees, who approved,
launched and commented, the approved revision's agents with the commands they
run, and each launch's agents with the version each reported.

**GitHub.** With your own token saved in Settings, GitHub (or given to the
server as `CONDUCTOR_GITHUB_TOKEN`), a ticket can be imported from a GitHub
issue or pull request, or linked to one: GitHub's title and state show beside
the ticket's own, and a link to a pull request shows whether it is merged and
its checks. A plan revision can hand over the issue's **Steps to reproduce**
(on when the issue has them) and the ticket's links as evidence, and the run
page's header then says "Launched from CND-12 · plan r2 · GitHub
acme/api#612". **Publish to GitHub** on the ticket composes one comment: your
own words, the parts you tick (the delivery links, the delivered candidate's
checks, the ticket's key and title; none to start), and "Close the issue as
completed" for an issue, off unless ticked; **Preview** shows the exact text
GitHub gets with its hidden marker said, and **Publish** posts it once, as the
token's account, however often it is pressed. The ticket's **Publications**
then say "Published to acme/api#612 by @alice at 14:02" with the comment's
link; one GitHub has not shown is "not confirmed" and is never sent again
(**Check** looks for it, **Publish as new** says the first may still appear).
Nothing else Conductor does says anything on GitHub. Remove in Settings stops
Conductor's use of the token; revoke it on GitHub.

**The keys.** On a project's page: **J** **K** (or the arrows) move, **Enter**
opens, **X** selects, **C** makes a ticket, and **S** **P** **A** **L** **M**
**O** set the status, priority, assignees, labels, milestone or owner of the
tickets selected, else of the focused one; **Escape** clears the selection,
then leaves the list, and on a ticket's page goes back to the list with its
row focused. They are plain keys, so they pause in a text field, a terminal
and a menu. In the command palette a key or a word of a title finds a ticket
(a key typed whole is first, Enter opens it), **→** on it offers Copy key, Set
status…, Set priority… and Assign to me, and **>** offers "New ticket in CND".
Every page is live: another browser's change shows without a reload, and an
edit made against what the page shows is refused, never lost, when someone
changed it first.

**From a shell.**

```bash
conductor dispatch projects                 # one line per project: key, name, open and done tickets
conductor dispatch tickets [--project CND] [--status ready]... [--q "cache key"] [--json]  # the whole list, a line a ticket
conductor dispatch show CND-12              # the ticket whole: its fields, description, criteria, links and last comments
conductor dispatch create --project CND --title "Try the CLI" [--description-file notes.md] [--priority high] [--owner Alice] [--label api]...
conductor dispatch edit CND-12 --status in_review --assignee +Bob --label -api --milestone 1.0 --horizon now
conductor dispatch comment CND-12 "the fix is in"
conductor dispatch accept CND-12 --note "checked by hand"
conductor dispatch link CND-12 --kind run --ref <run-id>   # or --kind delivery|external --url <url>
conductor dispatch link CND-12 --kind delivery --url <pr-url> --candidate <run>/build/2@<commit>  # the candidate it delivers, its checks' receipt kept
conductor dispatch plans CND-12             # the plan revisions, newest first: rN, id, crew, base, checks, state, approval, staleness
conductor dispatch plan show CND-12 [3]     # a revision whole: the approved one, else the newest, unless named
conductor dispatch plan propose CND-12 --crew team [--base main] [--reference internal/api/auth.go:40-60=the loop]... \
    [--attachment Spec.png]... [--comment 4]... [--constraints-file c.md] [--decision ship:approval:"Ship it?"@build]... [--note "why"]
conductor dispatch plan approve CND-12 3 --note "the operator's rationale"
conductor dispatch plan withdraw CND-12 2
conductor dispatch launch CND-12 [--plan 3] [--label "CND-12 Fix the login loop"]  # a managed run from the approved revision
conductor dispatch runs CND-12              # every launch, run and continuation, with what changed since each launch
conductor dispatch review CND-12 --candidate <run>/build/2@<commit> --verdict request_changes --file notes.json [--base <commit>] [--summary "…"] [--continue]
conductor dispatch reviews CND-12           # the reviews, newest first, with what Yardmaster did with each
conductor dispatch review show <id>         # a review whole, each finding with its latest mark
conductor dispatch review retry <id> [--continue]   # Request again: a refused request's next try
conductor dispatch findings CND-12 [--state open] [--candidate <run>/build/3@<commit>]  # located on the candidate, with what the repair said
conductor dispatch finding mark <id> --candidate <run>/build/3@<commit> --verdict resolved [--note "renamed"]
conductor crew recheck <run>/build/3@<commit>   # Check again: the failed candidate verified again, nothing changed
```

They take `--server`, `--token` and `--insecure` as `conductor crews` does
([Crews](#crews), From a shell), before the key for `comment`, whose text is
every word after the key, one that starts with `-` among them. `create` prints
the new ticket's key; labels and milestones are given by name; a write whose reply is lost to the network
is sent once more with the same operation id, which the server answers
without a second change: a launch resent is answered with the run it made,
never a second one. A plan revision is named by its number (`3` or `r3`, as
`plans` prints it) or its id; a revision's attachments by name and its
comments by number. No command makes or edits a project: the routes do
(`POST /api/dispatch/projects`, `docs/protocol.md`).

**From an attempt.** In a session of a run linked to a ticket, the agent reads
the ticket and comments on it, nothing more, with its session's own token; the
skill teaches it:

```bash
"${CONDUCTOR_BIN:-conductor}" task ticket                          # the ticket as Markdown (--json for its JSON)
"${CONDUCTOR_BIN:-conductor}" task ticket comment "found the cause"   # a comment of the run's member, agent:<member>
```

or the MCP tools `ticket_read` and `ticket_comment`. A run is linked to one
ticket at most; with none, both say so. In a run launched from a ticket both
say first what it was launched at ("As launched: CND-12 at revision 7, plan
revision 3, in .conductor/ticket.md. Now at revision 9: the description
changed; 2 comments since."): the run follows the ticket as launched, and a
change is a person's to decide.

**Compare approaches.** A ticket's plan revision can be an agent trial: **New
agent trial** on the Crews page asks for a task, the agents, a check and a
folder; the rest is under More options. It makes its crew from a goal, the criteria, the
checks and two to four candidates (each an agent and its approach), and the
launch from the approved revision says what it starts and asks you to send
the count of candidates you read. Each candidate works from the same base in
a lane of its own, and no lane reaches another's work. The ticket page's
**Trial results** (also linked from the run's header and its card) shows what
Conductor measured from git and the ledger alone (each candidate's commit,
size, dependency changes, test and build files, whether it shares commits
with another, and every check per candidate with whether the results are
comparable), and apart from it, under "Supporting information, not
evidence", what the agents, their reviews and Brakeman said (**Ask Brakeman
to compare** asks for a draft by hand). Once every lane has ended you select
a candidate, or None of these, with a rationale: nothing is preselected, and
the answer is final. It is the same decision on the card, Needs you and a
phone, and only you, the operator, answer it. The selected candidate then
goes on to review, repair and delivery (**Review the selected candidate**);
the others keep their branches and receipts and are labelled not selected.

## Accounts and capacity

**Settings → Accounts** lists the logins your agents use on this server, each
by the folder it lives in (Claude Code's `CLAUDE_CONFIG_DIR`, Codex's
`CODEX_HOME`), beside each tool's own default login; one may be made the
default of its tool. Conductor keeps no credential and reads nothing in a
folder. Every launch (a session, a resume, a crew member, a run's attempt, a
Brakeman turn) is bound to its login before its process starts, so a changed
default moves nothing already launched, and a resume continues on the login
it began on. A capacity panel's **Read now** asks the agent's own tool, through its own
commands, for that login's windows (each with its share used, its reset and
the provider's severity), its plan and the provider's credits, kept in memory
for a while and never read more than once in 5 minutes; Conductor's own count
of sessions sits apart, marked an estimate. The launch dialog, a crew's
launch sheet and a ticket's launch show each line's panel, which warns at a
window near its limit (the provider's warning or critical, or 90% used) or a
limit the provider reports, and launching stays yours to decide: capacity
never refuses, delays or moves work. Brakeman may read it, with its
**Capacity** switch on, and such a warning wakes it in the background (below).
From a shell, `conductor accounts` and `conductor capacity` (see
`docs/protocol.md`, Capacity).

## Brakeman

Brakeman is Conductor's sidekick agent: an agent of your own choosing, on your
own agent subscription, that Yardmaster runs for bounded turns to read what the
crews, the runs and Dispatch hold, explain it, and draft and propose what you
may then do. It observes, explains, drafts and proposes; nothing it writes
becomes work until a person acts, unless you grant it an operation to run
itself (below), and it answers no question, approves nothing and schedules
nothing. Each thing you ask is a **request**, each request one **turn** (a
fresh session of the agent, run as an ordinary run you can watch and stop),
and each turn hands back one **brief**. It is off until you turn it on, and a
switchyard has none (see `docs/protocol.md`, Brakeman, and
`docs/architecture.md`, Brakeman).

**Settings → Brakeman.** The agent (Claude Code or Codex today: an agent whose
adapter registers Conductor's tools and has a read-only mode); the account,
the folder its login lives in (`CLAUDE_CONFIG_DIR`, `CODEX_HOME`), empty for
its default login; the model, empty for the agent's default; the folder its
turns run in; whether Conductor's tools run without asking (without it the
agent asks before each one and the turn waits on you in Needs you). Then
what it may do, which starts from a preset: **Observe** (it reads and
briefs, drafting, proposing and running nothing), **Draft and propose** (it
drafts tickets, crews and handoffs and proposes operations, which you edit,
make and take) or **Act within grants** (as Draft and propose, and it runs
the operations you grant below). A preset only fills the Draft and Propose
switches and the grants under it, which stay there to change one by one: it
ticks no grant (Act within grants asks you to tick one, and with none saves
as Draft and propose), never turns on terminal screens and never changes the
agent, its account, its folder or its tools; settings no preset makes say
**Custom**. Then what it may see (runs, check logs, Dispatch, sessions,
touched files, capacity, and terminal screens, off until you turn them on);
its scope (all of it, or the projects, crews, runs and sessions picked from
the lists Settings shows or typed by id, and repositories added by folder;
an id saved but no longer listed stays as a chip you can take off); whether
it wakes on events, with its briefing times as a list of times (below); and,
under **Limits**, in view, its budget (15 minutes and 300 reads a turn, 40 turns and
240 minutes a day by default) and the background role's window, cooldown and
question wait (a value that would be refused is said at its field). The page's one Save sends it all at the
revision Settings read: changed elsewhere since, it is refused and your
edits are kept. A turn always runs in the agent's own read-only mode and
never with yolo. Under Codex, Settings says what that mode does not hold: Codex 0.163.0's
read-only sandbox leaves your own MCP servers (one yes away from writing) and
your exec-policy allow rules (a matching command runs outside it without
asking), and no flag isolates them, so a Codex turn is read-only only for an
account with neither.

**Asking.** **Brakeman**'s tile in the sidebar's foot (under More on a phone,
or G then B) opens `/brakeman`, whose ask bar is one line and a row of chips:
**Brief me since HH:MM** (since the last briefing kept; its caret takes
another time), **Explain this…**, **Prepare a decision…**, **Draft
tickets…**, **Propose a crew…** and **Prepare a handoff…** (each opens the
`@` list to name the runs, tasks, sessions, questions or tickets it is
about), **Overlapping changes** and **Find…**; a line typed alone is a
question, and `@` names what it is about. The same bar stands in a panel,
**Brakeman on this run** beside a managed run's tasks (in its Tasks view:
Explain this run, a handoff for the task selected, Overlapping changes) and
**Brakeman on this ticket** under a ticket's properties (Explain this
ticket, Prepare a decision, Draft tickets, Propose a crew), where it asks
about that run or ticket; the panel shows the latest brief about it (its
title and counts, linking to the brief), the request being read now, or
that Brakeman has said nothing about it, and is drawn only while Brakeman is
on or has said something about it. The palette's Brakeman rows (on a run,
**Ask Brakeman…** with a line, which switches to its Tasks view), Needs
you's **Ask Brakeman** and a task's **Ask Brakeman why** ask at once from
where you are; the task's answer stands under its row (its reading, its
evidence, Open the brief and Ask again), and the others say "Asked as br-n"
with Open. The
request shows queued, then running, with its progress (reads used of its
budget, time used of its deadline, what it read last) and its session and
run (watch the terminal, or Stop), then briefed; one turn runs at a time
and 8 wait. A brief arriving adds a count to the sidebar's Brakeman tile and
nothing else: no dialog, no toast, no change of page (the only toasts are
those that answer your own press). The count is the
server's, of the briefs not yet opened under your credential: people who
share one workbench token share one count, and a second server reading the
same records keeps no marks, so its pages count in the browser as before.

**The page.** Under the ask bar, **Now** is Conductor's own count, live,
with no agent turn and no budget: what needs you, what is working, what
finished and the tasks waiting on others, each a link, and a line of what
changed "Since the last briefing, at HH:MM" (runs ended, tasks failed,
tickets made ready, questions waiting, each by name). Then the latest
brief, the newest as you arrived (a newer one arriving later adds "A newer
brief: …" with Show, and changes nothing until you press it), and
**Earlier**, every closed request as a row that says its finding: its title,
its kind and what it was about, at most three counts ("1 decision, 3 facts",
or "no decision"), its age and who asked; filters (All, With a decision,
Briefings, Drafts), a search of the titles, readings and what they cite, and
Ask again for a request that ended with no brief. Opening a row shows its
brief in the card, with "Back to the latest". At the side, **In progress**
(the turn under way, its progress line, Watch and Stop, and the queue, each
with Cancel), **In the background** (the role's state in one sentence, its
next briefing, "Woken N times today", the day's budget, Pause or Resume, and
Activity, its wakes by name and the notes you keep) and **Notes**. On a
phone: the counts, the latest brief with what needs you open, and the ask
bar at the foot.

**A brief** leads with what needs you. Its head says its kind, its age and
what it is about, with **Copy as Markdown**, **Comment on a ticket…** and
**Share…**;
then its title and Brakeman's reading whole, marked "Brakeman's reading, not
a fact.", with its uncertainty. Then, each under its own heading and count:
**Needs you**, the decision cards (the question, what happened and what
waits on it, buttons that are Conductor's own, read from the live record: a
failed task's Retry or Accept anyway, sent with the revision Brakeman read,
so a run that moved is refused rather than acted on blind; a question
answered on its session page; "Brakeman recommends: …" said in words beside
them, never as the button, the alternatives under Details); **Proposed**,
the proposals, draft tickets and crews as forms you edit and **Create** (a
crew is saved and opened in the editor, never launched) and handoff
packages (below);
**What Brakeman did**, its acts and outcomes with their receipts; **What
changed**, the facts numbered, each with its evidence as links (a run, a
task, a check's receipt with its log's SHA-256, a ticket, a session, a
question, a file, an earlier brief), marked "changed since" when the record
moved after the brief was kept, and each of Brakeman's readings under the
last fact it reads; then comparisons; and a fold, **Provenance and all
evidence**, with the agent, model and version that made it, the request and
its reads. A decision card is marked as needing you only while its live
controls still offer something to do. **Copy as Markdown** puts the brief on
your clipboard with each kind under its own heading and Brakeman's reading
marked as such, its links as the app's paths. **Comment on a ticket…** posts
it, or a handoff, to a ticket you pick (the brief's own first) under your
name, in text you can edit first; past 16 KiB it says so and sends nothing,
never cutting it, and it says when the brief may quote a terminal screen or a
check log. A brief is never kept with a claim you cannot follow: the server
refuses one whose evidence names nothing or lies outside what Brakeman may
see.

**Share…** (an icon in the head's line on a phone, where Copy and Comment
are hidden) opens "Share with a crew's people": the people of the crews
whose runs the brief is about, as those runs were launched (at most three
runs read), each a chip with what they answer for that links to their page,
and a choice of crew when the brief names more than one. **Copy for them**
puts the brief on your clipboard (where the clipboard is refused,
the dialog says "The page could not copy: select the text
below and copy it by hand." and shows the text to select) and **Comment on
<ticket>…** opens the
comment dialog with the run's own ticket picked, each with their names as
the first line, above the brief's title: "For <crew>'s people: <name> (<what
they answer for>), …". A crew whose run was launched from no ticket says
"<crew>'s run was launched from no ticket: pick the ticket to comment on.",
and a brief about no run with a crew's people says "This brief names no run
with a crew's people: it goes with no names." No name, nor the crew's,
becomes a link, an address, a mention or markup: a name with `@` or `#`, or
the shape of an issue reference (`GH-12`, `owner/repo#1`), an address (a
URL scheme, `www.`) or an e-mail address is written as a Markdown code span,
in which neither a renderer nor a tracker links anything, and any other as
text with every punctuation character escaped. A line break in a name is a
space, and a character that draws nothing is written U+FFFD, but for the
zero-width joiners and the variation selectors a name keeps. Brakeman's own
text stays Markdown. The
comment goes under your name and, past 16 KiB, says so and sends nothing,
never cutting it. The dialog says what it is: "Conductor sends nothing and
notifies no one: you copy the brief, or comment it on a ticket, with their
names on its first line. No one gains a way to read the brief here. A
ticket's comment is read by whoever reads the ticket, and by the agents of a
run launched from it later." Conductor keeps no record that you shared and
makes no link to a brief.

**A handoff package to a task's next attempt.** On the Brakeman page, a
brief you asked as "Prepare a handoff" about a task draws, beside the
package's Copy and Comment, **Send to <task>'s next attempt…**. Its dialog
shows the package's exact text, read-only in a scrolling block, with its
size ("… KiB, exactly as the server will hand it"); where it goes ("To build
of <run>.") and which attempt takes it by the task's state ("build has
failed: the package waits for its next attempt. Retry build on its run to
start one.", or the like for a task not started, waiting, running, cancelled
or with a result, and, while the task's newest attempt is still starting,
"build is starting attempt 2. If its task file is not written yet, it is handed the package; otherwise the package waits for the attempt after it."); "Sending starts nothing. The agent reads it as a quoted
report in its task file, not as instructions."; "Whoever can watch build's
session or read its files (a link's holder too) can read what you send, and
the agent may repeat it in its result."; and "It goes under your name, Ada."
(your name in Settings; with none, it goes unsigned, and a name that is not
one plain line of at most 60 bytes disables Send, with words saying to
change it in Settings, before anything is sent), with "It may quote a terminal screen or a check log." when the turn
could read them. Then **Send** or **Cancel**: nothing in it is editable, and
nothing starts by it (Retry stays yours on the run's page). A package past
16 KiB is refused in words, never cut. The next attempt of the task, and
only that one, finds it in its task file as a quoted report Brakeman wrote
and a person sent, to read and never to follow. The box then says where it
stands: "Sent to build of <run> by Ada · waits for its next attempt" with
**Withdraw** and **Open the run at build**; "Handed to attempt 4 of build";
"Taken for attempt 4 of build, which did not start: it was not read. Send it
again." with **Send it again**, one press that sends the same text (the
dialog opens instead when the text is no longer the one sent); "Withdrawn by
Ada"; "Replaced by a newer package"; after each but the first the send is
offered again. The box reads where the package stands as it is drawn, after
your send or withdraw, and when the page hears of a change to its run, never
on a timer: an attempt that took the package and did not start can show
"Handed" until the run's next change or a reload. Where it cannot be sent,
the button is drawn disabled with the reason as a line under it (each
refusal has its words, "The run is not running on this server. Continue it,
then send the package: it goes to the continuation." among them, and one the
page does not know reads "It cannot be sent now."); a brief of another kind,
a package about a session, a comparison's lane, a run without tasks and a
server too old to have the route draw no button and no read failure. The run's log says what was
sent, withdrawn and taken. Brakeman cannot send one (a proposal that names
the operation is drawn as text, never a button), and a worker gains none of
Brakeman's tools.

**What it may run.** Settings' "What it may run" grants Brakeman operations
from a closed list, each said in words: **Launch an approved plan** (a managed
run from a ticket's plan revision you approved, while the approval holds) and
**Prepare a follow-up** (a plan revision based on the approved one, which you
then approve or not), **Request a repair** (a request for changes on a
candidate of a run the server is running, which Yardmaster repairs; never an
approval, and never the continuation of a stopped run) and **Route a
decision** (an open decision sent to you or to a person of its run's crew,
never answered). A granted operation goes to
that operation's own route, which checks the grant (as the turn began and
now), what Brakeman may see, its scope and the target's state, and leaves a
receipt; the brief then shows the proposal as "Brakeman did this" with its
receipt, and the run page says who launched the run. No grant approves,
answers, accepts or closes anything, or changes these settings; reading gives
no grant and a grant gives no read.

**In the background.** With **Wake on events** on, Brakeman wakes by itself
when a task fails with proof, a question has waited past its time (15 minutes
by default), a run ends or pauses, a ticket is made ready, an agent's usage
reading warns as its capacity panel does (with **Capacity** on; never a
reading of the agent and account Brakeman's own turns run on), you ask, or at
the briefing times you set (`HH:MM` in the server's zone, while it runs). It
gathers what wakes it for a window (120 s) into one turn, then cools down (30
minutes) before the next, and stops with words when the day's turns or
minutes are spent. Between turns no process runs and no model is polled, and
a restart carries on from Conductor's records (a batch that was gathering
fires once). A background turn's question is listed in Needs you and
notifies no one. A background brief that holds a decision no earlier
background brief held notifies once: a notification on this device ("Brakeman's
background brief br-14 holds 1 decision", which opens it) and the chime, as
your Alerts switches say, on the pages open then (each open page plays
its own chime, as for every other alert), and a POST to the webhooks that
list `brakeman_needs_you`; nothing of the brief's own words leaves the page,
and every other brief stays a count. How often it can happen is bounded by
the background role's own limits (its window, its cool-down and its turns
and minutes a day), with no cap of its own. The Brakeman page says the role's state once (an
unavailable one says why and what tries again), with Pause and Resume; its
wakes, each by name with what became of it, and the notes you keep from a
brief's facts (**Keep as a note**, given to every turn) are behind
**Activity**.

**From a shell**, with the workbench token (`--server`, `--token` and
`--insecure` as `conductor dispatch` takes them):

```bash
conductor brakeman ask briefing --since 18:00        # or explain --subject run:<run>, draft_tickets --subject ticket:CND-4, ...
conductor brakeman status                             # on or off, the turn in progress, the queue, today's turns
conductor brakeman list                               # the requests, newest first, each with its brief's title
conductor brakeman list --has decision --about run:<run> -q cache   # filtered: --kind, --has, --about, -q
conductor brakeman show br-12                         # a request whole, with its brief
conductor brakeman role on|off|pause|resume|status    # the background role
conductor guide [--section operations] [--json]       # what this server says the caller may do here
```

In a turn's session the agent uses the MCP tools `brakeman_request`, `observe`
and `brief_submit`, or `conductor brakeman request|observe|brief` with its
session's token, and, in a turn granted an operation, `act` or `conductor
brakeman act`; no other session sees them. Any agent in a Conductor session
can call the MCP tool `guide` (or `conductor guide`) to learn what this build
lets it do there, its limits and its receipts, from the running server; its
`briefs` section, and `brief_submit`'s input schema, give a brief's item kinds
with their fields, bounds and an example, so a turn needs no source to read. The
records are JSON files under `brakeman/` in the data directory: a restart
keeps every request and brief, and a **Brief me since…** with no time starts
where the last complete briefing's coverage ended, read from them, never from
a conversation.

Not built, and paid when it comes: routing a brief to a named person, push
delivery (a phone whose browser is closed hears nothing), briefings shared
across a workspace and a briefing scheduled from the cloud. No provider is
called for Brakeman, no seam waits for them and nothing is behind a flag.

## Yolo

With yolo on (`"yolo": true` in the config, `CONDUCTOR_YOLO` set to `1` or
`true`, or `conductor serve --yolo`), every agent the server launches skips its
permission prompts, and the server says so in a warning at startup.
`CONDUCTOR_YOLO` set to `0` or `false` turns the config file's `yolo` off. A
launch overrides the server: the Launch dialog has a **Yolo** switch, and
`POST /api/sessions` takes `yolo: true` or `false`; so does a crew (its
**Yolo**, in view on its Setup: the server's default, off, or on). Each built-in
carries a yolo recipe, arguments put after its command and your extra
arguments, and variables set in its environment through the same filtered
environment as its own `env` (a recipe cannot set `CONDUCTOR_*`):

| Agent | Recipe | What it turns off |
|---|---|---|
| Claude Code | `--dangerously-skip-permissions`; the warning Claude Code shows before its first such launch is skipped through the hooks settings file; and the repository trusted in its `.claude.json` | every permission prompt, and its folder-trust question; protected paths such as `.git` and `.claude` become writable; deny rules still apply |
| Codex CLI | `--dangerously-bypass-approvals-and-sandbox`, and the repository trusted for this launch | every approval **and the sandbox**: the agent reaches the network and the whole filesystem as the server's user |
| Antigravity | `--dangerously-skip-permissions`, and the folder it starts in trusted for this launch | every tool permission request, and its folder-trust question |
| Copilot CLI | `--yolo`, `COPILOT_ALLOW_ALL=true` | every tool, path and URL prompt, and its folder-trust question |
| Cursor CLI | `--yolo --trust` | command and MCP approvals, and its workspace-trust question |
| OpenCode | `--auto` | every permission that is not explicitly denied |
| oh-my-pi | `--yolo` | approvals, unless a deny policy matches (already its default) |
| aider | `--yes-always` | every confirmation, shell commands included |
| Goose | `GOOSE_MODE=auto` | tool approvals (already its default) |
| Amp | `--dangerously-allow-all` | every tool approval |
| DeepSeek Harness | `DSH_PERMISSION_MODE=danger-full-access` | its sandbox and every approval |

pi has no permission system to skip and Shell has nothing to ask, so they have
no recipe. The recipes of Claude Code, Codex and Copilot were checked against
the real CLIs; the others come from their documentation (the adapter matrix in
[docs/features.md](docs/features.md) says which). A session launched with its
agent's recipe shows a **yolo** badge in its header, its tile and the sidebar:
the badge means Conductor applied the recipe, not that no question can appear
(Claude Code still asks for trust in your home folder; see Crews). A planner and
Brakeman never run with yolo; with it on at the server, they ask nobody for trust
either. An agent without a recipe is launched
as it would be without yolo, with a note in its activity (and, for a crew
member, in the run's log) and no badge. Edit a recipe on the Agents page
(**Yolo recipe**) or in the catalog (`"yolo": {"args": [...], "env": {...}}`):
a saved agent that replaces a built-in and leaves `yolo` out keeps the
built-in's, and `"yolo": {}` gives it none. Sessions started with
`conductor host` take no yolo in this version.

## Resume and relaunch

An ended session (exited or stopped) offers **Resume** in its header, on its
tile on the run page (the Yard's grid shows only running sessions, so on the
Yard it is in the expanded view's header), on its row in the sidebar's
**Exited** section, and on an ended member's tile on the run page. Resume
starts a new session with the same agent, name, working directory, arguments
and yolo choice and, for a crew member, the same run, branch and worktree,
launched with the agent's resume arguments for its own session id:

| Agent | Its session id | Resumed with |
|---|---|---|
| Claude Code | chosen by Conductor at launch: `--session-id <uuid>` | `--resume <id>` |
| Codex CLI | reported by its notify payload (`thread-id`) | `codex resume <id>` |
| Copilot CLI | chosen by Conductor at launch: `--session-id <uuid>` | `--session-id <id>` |
| Antigravity | reported by its hooks (`conversationId`), once they are installed | `--conversation <id>` |
| Cursor CLI | reported by its hooks (`conversation_id`), once they are installed | `--resume <id>` |
| pi | chosen by Conductor at launch: `--session-id <uuid>` | `--session-id <id>` |
| Goose | chosen by Conductor at launch: `goose session --name cdr-<uuid>` | `goose session --resume --name <id>` |

The agent's conversation comes back; its permission mode and model come from
the new launch, which applies the yolo recipe again when the session had it.
An agent without a recipe (OpenCode, oh-my-pi, aider, Amp, DeepSeek Harness,
Shell), or one that has had no turn yet (Claude Code keeps nothing to resume
until it has been prompted), offers **Relaunch** instead: a fresh session, and
the toast says it started anew; a crew member that is relaunched gets its role
prompt again, while a resumed one gets none, since its conversation has it. The
original arguments are passed again, so a prompt given as an argument
(`claude "fix the tests"`) is sent again as well. One running session holds a
conversation: resuming it a second time while that one runs is refused. Resume
is there while the ended session is listed (`exitedRetention`, 10 minutes by
default) and, for a crew member, while the server keeps the run; a member of a
stopped run, and a hosted session, cannot be resumed in this version.
Once the session is no longer listed, or after a restart, its record in
History resumes the conversation (History, below).

A stopped run can go on in two ways. **Resume** on an ended member of a run
whose stop completed resumes that member in place and reopens the run: the
run is running again, the other ended members stay ended until you resume
them one by one, and **Stop** stops it again. **Resume as new run** (the run
page's header, or the run's row on the crew's Runs tab) starts a new run of the
crew in which every member whose conversation is resumable continues it in
its kept worktree and branch, without a new prompt (its next done starts the
members after it), while the others start afresh under their start rules;
the new run names the old one it resumed, and the old one names it.

## History

History answers what happened before: which session investigated a
failure, which design was rejected, what was last verified here, whether
another crew solved this. It is one search over what Conductor already
keeps (the managed runs' ledger with its check receipts, the run records,
Dispatch's tickets, comments and plan revisions, Brakeman's briefs) and
over a **record** of every session the server runs, which outlasts a
restart. It is local to the server's machine, needs no account, and only
the workbench token reads it (see `docs/protocol.md`, History, and
`docs/architecture.md`, History).

**Searching.** In the command palette, `~` searches history: `~
TestLoginRedirect` lists every row whose text holds those words, most
relevant first, grouped under the session or run each belongs to. `~`
alone offers four ready questions: **Failures and who investigated
them**, **Rejected designs**, **What was last verified here** and
**Sessions on this machine**, and the latest sessions. The plain search
shows a History group of the five best rows from three characters typed,
after Tickets, with **All history matches (~)** to switch. The words
follow Dispatch's search (the last word a prefix, `"a phrase"` in
quotes), and filters narrow it: `class:` (`said`, `decided`, `checked`,
`record`), `kind:`, `outcome:` (`failed`, `passed`, …), `project:`,
`repo:`, `host:`, `agent:`, `crew:`, `run:`, `ticket:`, `session:`,
`since:` and `until:` (`since:7d`). A search of common words is bounded:
it reads at most the 10,000 matches indexed most recently and ranks at
most 2,000 of them, and says so when it stopped. **History** under the sidebar's More (or Go to, `G H`)
opens `/history` on its Search: the same search with filter chips that write
those filters (Since first, the agents that have history before the rest, which
wait behind More agents; a pressed chip filled and ticked), the words and each
active filter listed under the search box with its own × and **Clear all**
beside them (Clear all takes off every filter and the words; Back puts them
back), the results under day headings (Today, Yesterday, Mon 16 Nov), each row
its name, its state in the sidebar's words, its time, one line of agent ·
repository · branch · id (a press copies the id) and its action written out
(Open, or Transcript for a session that ended, with Resume where the sidebar
offers it), every result paged with Show more, the query in the URL so a
search is a link. On a phone the results follow the search at once and the
groups wait behind **Filters**. Its second view, **Live** (`?view=feed`,
**G E**), is the live feed of what agents report from the moment the page
opened (Events and hooks), which agents report folded under its button.

**What a row says.** A badge for what kind of evidence it is, and the
kinds never mix: **Conversation** (something said: a session's line, a
chat message, an agent's report, a ticket comment, a brief's words),
**Decision** (a person's recorded act: a plan revision approved or
withdrawn, an acceptance, a close), **Checked ✓** or **Checked ✗** (a
receipt the server made by running something, passed or failed), or none
for a plain record (a run, a task, an attempt, a session). The same
sentence said in several places stays a row in each, with its own source
and place, and each row says how often: "said in 3 places", still
Conversation. Under the title, six fields: the source ("Claude Code
session", "check receipt", "plan revision"), the host, the project (its
key, or the repository's folder), the revision (a commit and branch,
`r2`), when, and whether the thing can still be opened ("live", "ended,
listed", "record only", "log kept", "worktree removed"). A failed check's
receipt also says which attempt was handed it and where it passed after:
"Investigated by build #2 · passed on build #2". A session
"investigated" a failure only when Yardmaster handed its attempt that
receipt; a session that merely mentions the failure is Conversation.

**Opening it.** Enter opens the evidence itself: a check receipt opens the
run page at its task, its attempt and that step's log, with the log's
SHA-256; a session opens its page while it is listed and its record
after; a ticket, a comment, a plan revision or a brief opens where its
own page shows it. → offers Open the session or its record, **Resume**
(below), **Find this elsewhere** on a receipt (the same command's
receipts in other crews' runs of the repository, those that hold the
failure's own line first, passed before failed; **Find this in every
repository** to widen it) and **Copy reference**.

**Session records.** Each record is a JSON file,
`history/sessions/<id>.json` in the data directory (0600): the agent with
its version and its own session id, the host and where it ran, the
folder, the repository, the branch and the commit before the process
started and at its end, the launch (its arguments, the yolo choice and
the variables' names, never a value), its crew, run, task and attempt,
and what passed through Conductor: the lines Conductor typed into it, the
questions it asked with their choices and how each ended, its chat, its
agent's reports and the files it touched. Never kept: what a person types
into a terminal or a reply box (it may be a credential), a typed answer's
text, a variable's value, a terminal's output, who joined or left.
Conductor never opens an agent's own transcript files. A record is at
most 64 KiB, and the newest 2,000 ended ones are kept. A session's record
page (`/history/sessions/<id>`) shows it, with **Forget** to delete it.
A session that `conductor host` runs has no record in this version.

**Resume from a record.** The record page's **Resume**, and → Resume in
the palette, start a new session that takes up the agent's own
conversation, after a restart as much as while the session is listed
(Claude Code's `--resume <id>`, Codex's `resume <id>`, as in Resume and
relaunch above). It is offered where the agent's session recipe allows
it, and says why not otherwise: never for a hosted session (its machine
resumes it), a crew member (resume it from its run), a managed attempt,
a Brakeman turn, or a launch whose arguments were too long to keep. No
record keeps a variable's value, so a record of a launch that had
variables resumes only without them, and says which were left out (a
session still listed resumes with its own launch, variables and all); a session the server
stopped observing while it ran asks a second time, since its process may
still be running. Each resume is a command with a receipt: asking again
with the same command id answers its receipt and never starts a second
session.

**Turning it off.** `history.sessions` (`CONDUCTOR_HISTORY_SESSIONS`, on
by default; Configuration below) off begins no record; the records kept
stay until forgotten. The index (`history/index.sqlite`) is a cache built
from the stores: it is never in an export, a restore refuses it, and
`conductor history reindex` rebuilds it. The session records are plain
files that `conductor export` carries.

**From a shell**, with the workbench token (`--server`, `--token` and
`--insecure` as `conductor dispatch` takes them):

```bash
conductor history search TestLoginRedirect outcome:failed       # the six fields, a row a line
conductor history show '<key>'                                  # one entry by the key Copy reference copies, its links and availability
conductor history similar '<key>'                               # a receipt's command in other runs of its repository (--everywhere)
conductor history sessions                                      # the records, newest first
conductor history session <id>                                  # one record whole
conductor history resume <id> [--without-env] [--confirm-lost]
conductor history forget <id> | --all
conductor history reindex                                       # rebuild the index from the stores
```

## Desktop app

Conductor also runs as a desktop app (macOS, Linux as deb, rpm and
AppImage, Windows through WSL 2): an Electron shell that starts the server
on a free loopback port with a workbench token minted for the run, opens the
workbench in a window signed in with it, keeps the server in the tray when
the window closes, and stops it when the app quits. Its **Settings** page
holds what the server starts with (the data directory, the allowed roots,
the default directory, yolo, reach) and restarts the server when those
change, which its save bar says first; **Open in browser**, in Settings › The app, opens the same server in your browser, signed
in. On Windows the server runs inside your WSL 2 distribution (the app sets
it up on first run; the agents are the ones installed there). While the
server starts, a small splash shows the version and what the app is doing.
Ctrl+= and Ctrl+- (Cmd on macOS) zoom the workbench, Ctrl+0 or View ›
**Reset Zoom to 100%** resets it, and the app remembers the level. Each
move shows the new level in the workbench for a moment ("110%", or "249%,
the largest" at a bound), without taking the focus, and the View menu
shows the level on a line of its own; a level other than 100% kept from
before is said once as the app starts.
The macOS, Windows and AppImage builds update themselves from the update
feed their package names (a package built with none has no updater and
never checks): the app checks on start and every six hours and downloads an
update in the background, and the update installs when you quit. The app
never opens a dialog for an update. The workbench says it once per version,
in a toast with **Restart to update**, and keeps a button in the sidebar's
header until the update installs or a newer one replaces it; the tray's
menu offers **Restart to update** too. Whichever asks, the workbench first
says what the restart ends: the server, and the sessions running on this
computer. An update the app downloaded that did
not install (it started again as the version before) is said once, with
the way to the app's log. The deb and rpm builds are updated by your
package manager.
The app opens the links agents open (`conductor open`, `open_url`,
`BROWSER`) in the browser the agent's settings name, on the computer the app
runs on, Windows for a server in WSL, reached over the workbench's own
connection to its server: nothing to configure. It finds the browser by its
name in its usual place (Program Files or your AppData on Windows,
/Applications on macOS, the PATH on Linux) and starts it with the profile
switch and the link as arguments, never through a shell; with no browser
named, or the one named not installed, the link opens in your default
browser, and a toast says when the one named was not found. The Agents
page's **Links open in** marks the browsers the app found.
`make desktop-dev` runs it from a checkout; `desktop/README.md` has the rest.

**Windows.** There is no Windows build of the server: the installer bundles
the Linux binary and the app runs it inside your WSL 2 distribution
(`wsl --install` once, restart, open the distribution to make your user).
The agents must be installed inside the distribution: the app asks your own
shell there (`$SHELL -ilc`, so nvm's, npm's and `~/.local/bin`'s programs
count) for its PATH and starts the server with it (a shell that prints
nothing in time is asked again, and again at the server's next start, so
Restart server in Settings repairs a start that was left with the plain
login shell's PATH); a `claude`, `codex` or
`npm` that Windows put on the PATH under `/mnt/c` is named on the Agents
page as found on Windows, not used. The settings' directories are the
distribution's own (`/home/<user>/…`), and the folder picker browses the server's own folders, so it lists the distribution's and never a Windows path;
projects under `/mnt/c` work but are slow, and need the Windows-folders
switch; keep repositories in the distribution's home.
WSL's default NAT mode stays as it is (the app never asks for mirrored
networking, which changes WSL for Docker and every other tool): for WebRTC
the app forwards one UDP port into the distribution itself and the server
advertises the Windows address, so sharing through a switchyard, or by a
paste invite, works from WSL with nothing to configure; the installer adds
the firewall rule for the port, and the Settings page offers it when it is
missing. You never configure Windows networking by hand for Conductor: a
plain link to the server inside WSL is for the distribution alone, and the
public-address path from WSL (the TLS listener mapped on the router) is the
app's to forward in a later round. Closing the
window keeps the server running in the tray; quitting the app stops it
with `kill` inside the distribution, never `wsl --terminate`, so your
other WSL shells are left alone.

## Shell completion

`conductor completion zsh` or `conductor completion bash` prints a completion
script: subcommands, flags (`conductor serve`'s `--examples` and `--yolo`
among them) and their values, and for `conductor up` the crew
ids, read from the server as you type through `conductor crews --ids` (which
prints ids only, and nothing, with exit 0, when there is no workbench token in
`CONDUCTOR_WORKBENCH_TOKEN` or the server in `CONDUCTOR_SERVER` does not answer
within two seconds). The ids are only ever offered as words: nothing the server
answers is run by your shell, and an id not shaped like a crew's is dropped on
both sides. Load it with `source <(conductor completion zsh)` in `~/.zshrc`
(after `compinit`), or let `conductor completion install` append a line that
does so, marked `# conductor completion`, to `~/.zshrc` or `~/.bashrc` (the
shell from `$SHELL`, or `--shell`; the file from `--rc`); run again it changes
nothing, since the installed line is matched as a whole line (spaces around it
aside; a comment of yours that contains the mark does not count), and it
refuses a file, a link or a directory that is not yours, naming it, or a link
of yours that leads to someone else's file. After a zsh install it says the rc
file must run `compinit` before that line.

## Configuration

`conductor serve --config conductor.json` reads a JSON file; every field has a
`CONDUCTOR_*` environment override. See [`conductor.example.json`](conductor.example.json).

| Key | Env | Default | Purpose |
|---|---|---|---|
| `listen` | `CONDUCTOR_LISTEN` | `:8080` | bind address |
| `publicUrl` | `CONDUCTOR_PUBLIC_URL` | `http://localhost:8080` | base for share links and the agents' notify URL; while it names localhost, a share link takes the address its request came through instead (see Sharing) |
| `workbenchToken` | `CONDUCTOR_WORKBENCH_TOKEN` | generated (kept in `<dataDir>/workbench-token` while the server runs) | the operator's token: opens the workbench and every management route (the old names `adminToken` and `CONDUCTOR_ADMIN_TOKEN` are still read, with a warning at start) |
| `hostTokens` | `CONDUCTOR_HOST_TOKENS` | workbench token only | tokens accepted from `conductor host` |
| `allowedRoots` | `CONDUCTOR_ALLOWED_ROOTS` | current directory | where server sessions may run |
| — | `CONDUCTOR_PRESSED_ROOTS` | none | set by the desktop app: the folders it allowed while its server ran, a JSON array of `{path, confirmed?}`, kept apart from the folders typed in Settings. The server judges each again as it starts, as when it was allowed (its own real path, owned by the server's user, neither refused nor wider than the kind it was confirmed as); one that fails, or is not there, is not used for that run. |
| `defaultCwd` | `CONDUCTOR_DEFAULT_CWD` | current directory | working directory when a launch omits one |
| `allowedOrigins` | `CONDUCTOR_ALLOWED_ORIGINS` | same host | extra WebSocket origin patterns |
| `iceServers` | `CONDUCTOR_ICE_SERVERS` | Google STUN | handed to browsers and hosts |
| `relayTimeoutMs` | `CONDUCTOR_RELAY_TIMEOUT_MS` | `8000` | wait before falling back to relay |
| `viewerRelayKBps` | `CONDUCTOR_VIEWER_RELAY_KBPS` | `128` | what the viewers of one address send hosted sessions' hosts through this server a second, all of them together, in KiB (relayed frames and signaling; one bucket per address, a burst of twice that and never less than 4 MiB, so three 1 MiB saves at once pass at once): a viewer past it is slowed, never cut; on a switchyard and a plain server alike; `0` is no bound |
| `fileView` | `CONDUCTOR_FILE_VIEW` | `view` | who may read session files |
| `scrollbackBytes`, `maxSessions`, `maxViewersPerSession`, `exitedRetention`, `envPassthrough` | matching `CONDUCTOR_*` | see example | limits |
| `catalog` / `catalogPath` | `CONDUCTOR_CATALOG_PATH` | built-ins | launchable agents |
| `dataDir` | `CONDUCTOR_DATA_DIR` | `~/.conductor` (an older `conductor.d` next to the config, or in the current directory, is kept while `~/.conductor` holds no server data, when it is a real directory owned by the server's user) | UI-managed state; must be writable, best outside `allowedRoots` |
| `webhooks` | `CONDUCTOR_WEBHOOKS` (a JSON array) | none | where the server POSTs events, see [Webhooks](#webhooks) |
| — | `conductor serve --token-env NAME` | off | the workbench token is the value of the environment variable `NAME`: it takes the place of a configured token (`workbenchToken`, `CONDUCTOR_WORKBENCH_TOKEN`) and of a generated one. Refused at start, with nothing written or bound and no other token taken instead, when the flag's value is not a variable's name (an empty one included) or the variable is unset or empty; no error or log line repeats what the flag was given. The variable is taken out of the environment the server hands on, so no process it starts inherits it, and its value is printed, logged and kept nowhere (not in the `--print-listen` line, not in a token file). For a server started by a program that holds a token an argument should not carry, such as a tree of this repository's own manifest |
| — | `conductor serve --secrets-stdin` | off | the workbench token, and the desktop app's key, are read from the first line of stdin, one JSON object `{workbenchToken, desktopKey?}`, before anything else is read, written or bound: they take the place of a configured token and of a generated one, and reach the server through no environment variable or argument. Bounded to 4,096 bytes and 60 s; unknown fields refused; the key 32 to 256 characters of A-Z, a-z, 0-9, `_` and `-`; no error repeats a byte of the line. Not with `--token-env`, and not for a switchyard (`conductor switchyard` has no such flag). The desktop app starts its server so; with a key, the app alone may allow one more folder while the server runs. |
| — | `conductor serve --print-listen`, `--exit-on-stdin-close` | off | for a parent process (the desktop app): once listening, print one JSON line to stdout, `{listen, publicUrl, pid, version, workbenchToken?, tlsListen?}` (the token only when generated for this run); and shut down when stdin closes, so a parent that dies takes the server with it. A `publicUrl` that names this machine follows the port the listener got (`--listen 127.0.0.1:0`) |
| — | `CONDUCTOR_DESKTOP_DIR` | none | the desktop app's own directory, named by the app for the server it starts (on Windows, its folder in the Windows profile as WSL mounts it): no session's file read reaches it; an absolute path, not a config-file key |
| — | `CONDUCTOR_EXAMPLES` | off | `1` or `true` seeds the example crews once at startup, as `conductor serve --examples` does; not a config-file key |
| `switchyard.enabled` | `CONDUCTOR_SWITCHYARD` (`1`/`true`), or `conductor switchyard` | `false` | coordinate hosted sessions and launch nothing: the launching routes answer `403 switchyard` (see [Switchyard](#switchyard)) |
| `switchyard.relay` | `CONDUCTOR_SWITCHYARD_RELAY` (`1`/`true` on, `0`/`false` off) | `true` | on a switchyard, relay the terminal for viewers whose WebRTC fails; off, they get `relay_off` and relay-only hosts are refused |
| `switchyard.relayKBps` | `CONDUCTOR_SWITCHYARD_RELAY_KBPS` | `0` (no bound) | on a switchyard, how much one host may send through the relay a second (its relayed output and its messages), in KiB, with a burst of twice that and never less than 4 MiB (three 1 MiB files a viewer reads at once pass at once): a host past it is slowed, never cut; a public switchyard's protection against a session that streams |
| `switchyard.openHosts` | `CONDUCTOR_SWITCHYARD_OPEN_HOSTS` | `false` | on a switchyard, register a host that presents no token, under the per-address bounds below; a wrong token is still refused, and a host token marks a trusted machine outside them |
| `switchyard.openHostSessions` | `CONDUCTOR_SWITCHYARD_OPEN_HOST_SESSIONS` | `4` | live hosted sessions the open hosts of one address may hold |
| `switchyard.openHostRegistrationsPerMinute` | `CONDUCTOR_SWITCHYARD_OPEN_HOST_REGISTRATIONS` | `6` | how often one address may register an open host |
| `switchyard.openHostRelayKBps` | `CONDUCTOR_SWITCHYARD_OPEN_HOST_RELAY_KBPS` | `128` | what the open hosts of one address relay a second, all of them together, in KiB (one bucket per address, a burst of twice that and never less than 4 MiB, as `relayKBps`); `0` falls back to `relayKBps`, per connection |
| `switchyard.openHostLinks` | `CONDUCTOR_SWITCHYARD_OPEN_HOST_LINKS` | `32` | the links the open hosts of one address keep on the switchyard at a time (kept links outlive restarts, so they are counted); past it, a link whose host has been gone more than five minutes gives its place to the new one and is ended, and with none such the request is refused with `link_refused`; a host that made links with a host token and comes back without it counts them here from then on, and those past the bound end, the oldest first |
| `switchyard.allowedOrigins` | `CONDUCTOR_SWITCHYARD_ORIGINS` (comma-separated host patterns) | `127.0.0.1:*`, `localhost:*` | the browser origins a switchyard answers across origins on the join route and accepts on a hosted session's WebSocket: the desktop app's own workbench |
| `switchyard.appURL` | `CONDUCTOR_SWITCHYARD_APP_URL` | `https://github.com/rocksolidlabs/conductor/releases` | where a switchyard's pages send a visitor for the desktop app (Get the desktop app): an `https://` URL of at most 200 bytes of printable ASCII, its host name letters, digits, hyphens and dots (no IP address, no user name or password), its port 1 to 65535, and written as it parses (its host in lower case, no `:443` and no leading zero in its port, a character such as a quote in its path percent-encoded), which the pages link as written; anything else is a config error that stops the server at start. The 200 bytes bound the text set: the pages write an apostrophe or a parenthesis, and in a query a quote and a few others, as three characters |
| `agents.selfService` | `CONDUCTOR_AGENT_SELF_SERVICE` (`1`/`true` on, `0`/`false` off) | `true` | an agent may form a crew from its session, add members to its run, read its run and mint a view-only link to itself, with its session's own token (see [Agents that form crews](#crews)) |
| `agents.mcp` | `CONDUCTOR_AGENT_MCP` (`1`/`true` on, `0`/`false` off) | `true` | register `conductor mcp` with agents that take an MCP server at launch (Claude Code, Codex), so the skill's reports and crew actions are tools |
| `agents.installSkill` | `CONDUCTOR_AGENT_INSTALL_SKILL` (`1`/`true` on, `0`/`false` off) | `true` | a launch puts the Conductor skill in the agent's skills directory, in the server user's home, once per agent per server start (see [The Conductor skill](#events-and-hooks)) |
| `crews.managed` | `CONDUCTOR_CREWS_MANAGED` (`1`/`true` on, `0`/`false` off) | `true` | a crew with tasks may launch as a managed run (#334); off, such a launch answers `409 managed_off` while managed runs' records stay readable |
| `crews.waitForRoom` | `CONDUCTOR_CREWS_WAIT_FOR_ROOM` (`1`/`true` on, `0`/`false` off) | `true` | a crew waits to begin, and says so, while the machine has less than 10 GB of free disk or 2 GB of available memory (on a small machine a tenth of what it has, when that is less), and begins by itself once there is room; off, every crew begins at once |
| `history.sessions` | `CONDUCTOR_HISTORY_SESSIONS` (`1`/`true` on, `0`/`false` off) | `true` | keep a record of every session the server runs in `history/sessions/` of the data directory (its agent, host, folder and commits, its launch without the variables' values, the lines Conductor typed, its questions and how each ended, its chat, its agent's reports and files touched; never what a person types into a terminal or a reply box), at most 64 KiB a record and the newest 2,000 ended ones (records still open are not counted); off, no record is begun and those kept stay until forgotten (`DELETE /api/history/sessions`) |
| `checks.maxConcurrent` | `CONDUCTOR_CHECKS_MAX_CONCURRENT` (1 to 64) | none | how much heavy work of the crews runs at once at most: the checks of their results, and the tests and builds their agents hand over. Without it as much runs as the machine has room for, and the rest waits in line |
| `yolo` | `CONDUCTOR_YOLO` (`1`/`true` on, `0`/`false` off) | `false` | launch every agent with its yolo recipe, skipping its permission prompts, unless a launch or a crew says otherwise; `conductor serve --yolo` turns it on (see [Yolo](#yolo)) |
| `paths.browse` | `CONDUCTOR_PATHS_BROWSE` | `roots` | what `GET /api/paths` may list: `roots` (the allowed roots alone) or `any` (every directory the server's user can read, asked for with `scope=any`); the desktop app sets `any` for its own server, whose Settings picker chooses the roots and the data directory |
| `reach.mode` | `CONDUCTOR_REACH` | `auto` | how the server finds out it can be reached from outside its network: `auto` asks a STUN server for the public address and, once there is a TLS listener, maps its port on the router (UPnP IGD, PCP or NAT-PMP, renewed and deleted on shutdown; plain http is never mapped); `manual` asks for the address only, for a port you forwarded yourself; `off` asks nothing. `GET /api/reach` reports the result; the Share dialog says what a link reaches |
| `reach.publicPort` | `CONDUCTOR_REACH_PUBLIC_PORT` | `443` | the port on the public address for the TLS listener: mapped in `auto`, forwarded by you in `manual` |
| `reach.publicPort80` | `CONDUCTOR_REACH_PUBLIC_PORT_80` | `false` | also map port 80 to the plain listener, for an ACME `http-01` challenge |
| `reach.stunServer` | `CONDUCTOR_REACH_STUN` | first `stun:` of `iceServers` | the STUN server that answers the public address |
| `tls.listen` | `CONDUCTOR_TLS_LISTEN` | `:8443` once a certificate source is set | the TLS listener, serving the same workbench; `reach.publicPort` (443) is mapped to it. HTTP/1.1 only; no redirect from the plain listener |
| `tls.acme` | `CONDUCTOR_TLS_ACME=1` and the keys below | off | a certificate from Let's Encrypt (or `caDirectory`) through ACME, kept under `dataDir/tls`, renewed on its own (at two thirds of a short certificate's life, thirty days before a long one's end, or when the CA suggests), see [TLS](#tls) |
| `tls.acme.email` | `CONDUCTOR_TLS_ACME_EMAIL` | none | the account's contact |
| `tls.acme.domains` | `CONDUCTOR_TLS_ACME_DOMAINS` (comma-separated) | none: the public address | DNS names or IP addresses the certificate is for; empty orders an IP-address certificate for the address reach finds, once its port is mapped |
| `tls.acme.challenge` | `CONDUCTOR_TLS_ACME_CHALLENGE` | `tls-alpn-01` | `tls-alpn-01` (answered on the TLS listener through the mapped 443), `http-01` (on the plain listener through a mapped 80: `reach.publicPort80`) or `dns-01` (names only, through `dnsProvider`) |
| `tls.acme.dnsProvider`, `tls.acme.dnsEnv` | `CONDUCTOR_TLS_ACME_DNS_PROVIDER`, `CONDUCTOR_TLS_ACME_DNS_ENV` (`K=V,K=V`) | none | `cloudflare`, `exec` or `httpreq`, with its settings under lego's names (`CLOUDFLARE_DNS_API_TOKEN`, `EXEC_PATH`, `HTTPREQ_ENDPOINT`, …); never logged or shown |
| `tls.acme.caDirectory`, `tls.acme.profile` | `CONDUCTOR_TLS_ACME_CA`, `CONDUCTOR_TLS_ACME_PROFILE` | Let's Encrypt; `shortlived` for IP addresses | the ACME directory (`https`), and the certificate profile |
| `rendezvous.enabled` | `CONDUCTOR_RENDEZVOUS` (`1`/`true` on, `0`/`false` off) | `true` | publish every session to a switchyard, where share links are minted and work from anywhere; off, links work where this server is reachable |
| `rendezvous.server`, `rendezvous.token` | `CONDUCTOR_RENDEZVOUS_SERVER`, `CONDUCTOR_RENDEZVOUS_TOKEN` | `https://switchyard.rslabs.net`, no token | the switchyard every session is published to, through the host protocol (as `conductor host` does), named by its address alone (a path allowed: a user name, password, query or fragment in it is a config error that stops the server at start); the token is optional (a host token of a private switchyard, or a trusted seat on the public one); the session is listed there as hosted by this server (`rendezvous.hostName`, the machine's name by default), its viewers served over WebRTC or the relay (`rendezvous.relayOnly`), and share links minted there; the local session's activity records where it is published. The switchyard is told the session's name, agent and folder's last element and its status and attention state, never its command line, OS user, branch, chat or activity; a stop it sends ends the publication, not the session |
| `rendezvous.insecure` | `CONDUCTOR_RENDEZVOUS_INSECURE` (`1`/`true`, `0`/`false`) | `false` | allows a `rendezvous.server` that is plain `http://` on another machine (not `localhost` in lower case, `127.0.0.0/8` or `::1`), which is otherwise a config error that stops the server at start; what is published there then travels in the clear and unverified, and the server logs a warning as it starts. A switchyard on this machine needs nothing |
| `ice.udpPort`, `ice.publicIp` | `CONDUCTOR_ICE_UDP_PORT`, `CONDUCTOR_ICE_PUBLIC_IP` | none | how this server's published sessions (`rendezvous`) gather their WebRTC candidates: one UDP port for every connection, and the address advertised as this machine's in place of its interfaces' own, for a forwarder in front of it (the desktop app on Windows, in front of WSL); with the address set, the connections gather on its family alone, so a machine's IPv6 addresses are never advertised beside an IPv4 forwarder's |
| `tls.certFile`, `tls.keyFile` | `CONDUCTOR_TLS_CERT_FILE`, `CONDUCTOR_TLS_KEY_FILE` | none | a certificate of your own (PEM, with its chain), re-read when the files change; exclusive with `tls.acme` |

### Upgrading

The server keeps UI-managed state (agents added on the **Agents** page, crews,
the hook files) in a data directory that it must be able to create and write
at startup. Unless `dataDir` or `CONDUCTOR_DATA_DIR` says otherwise, that is
`~/.conductor` in the home of the user running `conductor serve`. Earlier
versions used `conductor.d` next to the config file, or in the current
directory without one. A server that finds that old directory, and no server
data in `~/.conductor` (`catalog.json`, `crews/` or `crews.json`; the `hooks/`
that `conductor host` writes there does not count), keeps using it and logs a
warning naming both paths. It keeps it only when it is a real directory, not
a symbolic link, owned by the user running the server: its `catalog.json`
chooses the commands agents run, and anyone may make a `conductor.d` in a
shared directory. A symbolic link or another user's directory under that
name, when it would be kept, stops the server with an error naming it, its
owner and the two settings; set `dataDir` or `CONDUCTOR_DATA_DIR` instead.
To move it, stop the server, move the files in it
into `~/.conductor` (`hooks/` need not move: the server writes it at every
start) and start it again; to keep it, set `dataDir` or `CONDUCTOR_DATA_DIR`
to it. When both `~/.conductor` and the old directory hold server data, the
server uses `~/.conductor` and logs a warning naming the old directory, which
it does not read. Crews an earlier version kept in one `crews.json` move at
the first start to a file each in `crews/<id>.json`, and `crews.json` is
renamed `crews.json.migrated`, which keeps every crew as it was. An agent
override saved on the **Agents** page by an earlier version holds its env
values in full; at start the server stores `***` in
`catalog.json` for every one equal to the config's (and logs the agents it
changed), so that key follows the config from then on and a secret rotated
after the upgrade reaches the agent. A server started without a home directory
(no `HOME`, as some services run) keeps using an old directory too, and needs
`dataDir` or `CONDUCTOR_DATA_DIR` only when there is none. A directory the
server cannot create stops it with `data directory … is not usable`. The Docker
image sets `CONDUCTOR_DATA_DIR=/var/lib/conductor`, declared as a volume. At startup the
server logs the directory it uses, and warns when it overlaps an allowed root:
agents working there can read and commit its secrets.

### Export and restore

`conductor export` writes the data directory as one zip file, and
`conductor restore` puts one into an empty data directory on any machine,
where the next `conductor serve` opens it as its own: the agents saved on
the **Agents** page, the crews, the runs' records and the ledger (what ran
at the export shows as interrupted, as after a restart), Dispatch with its
attachments, a switchyard's links (their hashes; the tokens were never
kept) and the hook assets.

```sh
conductor export                                 # the running server, by CONDUCTOR_SERVER and CONDUCTOR_WORKBENCH_TOKEN
conductor export --server URL --token T --out conductor.zip
conductor export --data-dir DIR [--config FILE]  # a data directory no server runs on
conductor restore conductor.zip [--config FILE] [--data-dir DIR]
```

`conductor export` asks the running server (`GET /api/export`), which
snapshots its databases while it writes; the server and the token are
taken as `conductor up` takes them, and a plain `http://` server on another
machine is refused without `--insecure`. With `--data-dir` it reads a
stopped server's directory itself, holding `restore.lock` there while it
reads (below), and is refused while a server runs on it or when the
directory holds no server data; `--config` names the config that server
runs with. The archive goes to `--out`, by default
`conductor-export-<UTC time>.zip` in the current directory, made 0600,
never over an existing file and, with `--data-dir`, never inside the
directory it reads. It leaves out the
workbench token, the locks, the temporary files, `tls/` (a new machine
gets its own certificates), `ext/` and the history's index (a cache the
next server rebuilds from the stores; the session records go in), and
lists what it left out in its manifest. **The archive holds your agents' env values in full**, the
configured ones they inherit among them, so that the restored agents
launch as they did with no config at all: keep it as you keep the config.

`conductor restore` goes into `--data-dir`, or else the directory
`conductor serve` would use with the same `--config` and environment
(`dataDir`, `CONDUCTOR_DATA_DIR`, the older `conductor.d` rule of
[Upgrading](#upgrading), then `~/.conductor`), which it prints before it
writes anything. It refuses a directory that holds server data
(`catalog.json`, `crews/`, `crews.json`, `runs/`, `dispatch/` or
`links/`; `hooks/` is replaced) or that a server runs on, checks the whole
archive before it writes a byte, and renames what it staged into place,
never over anything. From before its first byte to after its last rename
it holds `restore.lock` in the directory, which `conductor serve` takes
too while it starts (and `conductor export --data-dir` while it reads), so
none of them runs on it while another does. A serve or an export that was
killed leaves the file, and the next one takes it over; a restore that was
cut short leaves it too, and every later restore, export or serve is
refused with a message naming it, to remove before you start over. On a machine whose config holds the same agents and
values, the restored server's start masks those values again, so the
agents follow that config from then on.

`conductor restore --provider` asks the sync store built into the app for
this device's latest copy instead of a file, and installs it the same way,
printing the store's name and the bytes as they arrive (Ctrl-C stops it,
nothing installed); the open-source build has none, so there is nothing to
restore and nothing changes.

The desktop app starts its server with a data directory of its own, which
the CLI's default does not know; its **Settings** page names it. By default
it is `conductor` in the app's directory (`~/Library/Application
Support/Conductor/conductor` on macOS, `~/.config/Conductor/conductor` on
Linux) and, on Windows, `~/.local/share/conductor/data` inside the WSL
distribution the server runs in, where the command runs too (the app puts
the binary at `~/.local/share/conductor/bin/conductor` there). Quit the app
first, then give that directory as `--data-dir` to `conductor export` or
`conductor restore`.

### Agent catalog

Built-in entries, one for each agent with a hook adapter (see
[Events and hooks](#events-and-hooks)): `claude`, `codex`, `agy`, `copilot`,
`cursor` (runs `cursor-agent`), `opencode`, `pi`, `omp`, `aider`, `goose`,
`amp` and `dsh`, then `shell` (the account's own shell as a login shell,
chosen as each session starts: `SHELL`, else the system's record of the
account, else `/bin/bash -l`; it takes no extra arguments). Add your own or
override an entry by ID (an override of `shell` starts exactly its own
command):

**Identity.** The catalog lists each agent as available when a program of
its command's name is on the server's `PATH`; a name proves little (`goose`
is also a Go migrations tool). For an agent with a hook adapter the server
also runs the program with its version flag, argv only in a spartan
environment, and matches the answer against what the agent prints: the
**Agents** page then shows "Claude Code 2.1.287" or "Codex CLI 0.159.0".
A known other program of the agent's name (the `goose` migrations tool) is
not the agent: the catalog lists that agent as not installed, the tooltip
naming what the program printed, the Launch dialog leaves it out and every
launch of it is refused. A verified check that matches nothing (a new
release may print its version differently) keeps the agent offered with a
"Not Claude Code" warning; a crew with it is refused, and a plain launch
goes ahead with the note in the session's activity. Claude Code's and Codex's version lines were
verified live; the other adapters' come from their documentation and refuse
nothing until the nightly recipes job confirms them. `probe: false` on an
agent turns the check off; `POST /api/catalog/check` runs it for an adapter.
`GET /api/catalog` carries the result as `identity`.

**Browser.** `"browser": {"name": "edge", "profile": "Profile 2"}` on an
agent names where its links open (`chrome`, `edge`, `firefox`, `brave` or
`safari`; a profile directory for the first, second and fourth); none is the
default browser.

```json
{
  "catalog": {
    "agents": [
      { "id": "claude", "name": "Claude Code", "command": ["claude", "--model", "opus"], "allowArgs": true },
      { "id": "my-tool", "name": "My tool", "command": ["/opt/tool/bin/run"], "env": { "TOOL_HOME": "/opt/tool" } }
    ]
  }
}
```

Commands are argv arrays and never pass through a shell. `allowArgs` lets the
launch form append extra arguments. `disableDefaults: true` drops the built-ins.
`icon` names a Lucide icon (`i-lucide-…`). The workbench carries the icons it
uses and fetches none at runtime: the built-in agents' icons, `i-lucide-wrench`
and `i-lucide-bot` (`web/app/utils/agentIcons.ts`). Any other name shows the
generic agent icon.

**Adding agents from the UI.** Admins can add, change and hide agents from the
**Agents** page (**Add agent**) without editing the config file. The changes are
saved as `catalog.json` in the data directory (`dataDir`) and layered over the
configured catalog at startup: an agent with the ID of a built-in or configured
one replaces it, and deleting that entry brings the original back. Such an
entry inherits what it leaves out: the original's `adapter`, `signal`, `site`,
`yolo` recipe, `trustPrompt`, `trustAnswers`, `prompt` recipe and `session` recipe (an explicit `"yolo": {}` or
`"session": {}` says it has none), and every `env` value it holds as `***`,
which the Agents page stores
for a value the form did not change (or one equal to the original's), so a
change to that value in the config file reaches it. Env keys it does not list
are not inherited: an API client that omits `env` drops every value of the
original, and a key the config file adds later does not reach the entry. An
agent in the config file that replaces a built-in replaces it whole. Hiding an
agent removes it from the launch dialog and lists it under **Hidden** on the
Agents page, where **Restore** brings it back as it was; sessions already
running are not affected. **Clone** makes a copy of an agent with its whole
configuration (its hooks, trust answers, startup questions, session recipe
and stored values included) under a name and ID of its own, so that, say, a
second Claude Code account runs beside the first under its own
`CLAUDE_CONFIG_DIR`; a copy launched with that variable set also gets the
Conductor skill under that directory. The config file is never written. The server
refuses to start when `catalog.json` cannot be parsed or holds an invalid
agent, rather than overwrite it. The form checks the command against the
server's `PATH`, and an agent whose program is missing there can still be
saved, for use with `conductor host`; a command given as a relative path
(`./agent.sh`) is not looked up there, and the form says it is resolved at
launch in the session's directory.

**Installed agents.** The Agents page says which agents are installed on the
server (the program of their command resolves there, checked on every visit
and kept for 30 seconds; a check that takes more than two seconds, as on a
`PATH` that reaches a stalled network mount, shows the agent as installed
meanwhile) and links to the website of an agent that has one: all built-ins
but Shell name theirs, and the form takes one (`site`, an `https://`
address) for an agent you add. Any program of that name on the server's `PATH`
counts, so the Go migration tool `goose` makes the Goose agent show as
installed, and a command given as a relative path (`./agent.sh`) counts as
installed, because it resolves in the session's directory. The Launch dialog's
**Server** tab offers only the installed ones (**My machine** offers them all:
what is installed there is your machine's business), the crew editor marks the
others, and a crew whose member's agent is not installed is refused at launch.

Every agent, from the config file or the UI, is held to the same limits: the ID
matches `[a-z0-9-]{1,32}`, the name is at most 60 characters, the description
200, `command` has at most 32 elements of at most 4096 bytes each, `env` has at
most 32 keys, `envPassthrough` (names of server environment variables the agent
may inherit) at most 32 names, an `env` key or `envPassthrough` name is at most
128 bytes and an `env` value at most 16384 bytes, `cwd` is at most 4096 bytes
without NUL, `icon` matches `[a-z0-9][a-z0-9:-]{0,63}`, `site` is an `https://`
URL with a host name and a valid port, no user info or white space, of at most
200 bytes, and a signal `pattern` (a regular expression) at most 200 bytes that
does not match an empty line. An `adapter`, if an agent names one, matches
`[a-z0-9-]{1,32}` and must be one Conductor has, in the config file (or the
catalog file) as on the Agents page: the server refuses to start with an
unknown one. A `yolo` recipe has at most 16 `args` of 1 to 4096 bytes without
NUL and at most 16 `env` variables, each named like an `envPassthrough` name
but never `CONDUCTOR_*`, with a value of at most 4096 bytes; its values are
shown as they are, not masked: they are switches, not secrets. A `trustPrompt`
(the words of the agent's workspace-trust question, which holds a crew prompt)
is held to the rules of a signal pattern. A `session` recipe has at most 16
`startArgs` and 16 `resumeArgs` of 1 to 4096 bytes, `{id}` a whole argument and
once in each list that has any, `newId` `uuid` or `name`, `idFrom` `hook` or
nothing, `idPolicy` `latest` or `lowest`, startArgs or `idFrom` to say how the
id is known, and an `idPattern` anchored with `^` and `$`, at most 200 bytes,
that matches neither an empty id nor one that begins with a dash.

## Security model and limits

- The workbench token gates launching, listing, stopping, link management and
  editing the agent catalog of its own server, and is control on every
  session there; share tokens grant their role on one session; host tokens
  only allow registering hosted sessions. A switchyard that admits open
  hosts registers a host with no token at all, limited per address (sessions
  held, registrations a minute, relayed bytes). Tokens are compared in
  constant time and stored hashed. A crew run's link grants its role on every
  member session of that run, members added to the run later included, and
  on no other session.
- A switchyard is trusted with the sessions published to it. It mints and
  checks their share links and tells the publishing machine each viewer's
  role, which the machine accepts: a switchyard could let anyone in, with
  either role. It receives each session's name, agent and folder's last
  element, the machine's name, and the session's status and attention state;
  a Conductor publishing there sends it no command line, OS user or branch,
  and no chat, activity, attention words or prompts Conductor types for
  crews (`conductor host` treats its server as your own and sends it all).
  It carries the WebRTC signalling, so it could place itself between both
  ends of a direct connection, and it reads whatever it relays: the
  terminal, files and chat of a viewer relayed through it. Its operator's
  workbench token lists the sessions published there and can end a
  publication (the session runs on at home), and has no role on them: it
  views, controls and shares none. Publish only to a switchyard whose
  operator you trust: `rendezvous.enabled: false` (Settings → Switchyard in
  the desktop app) keeps sessions off it, and `conductor switchyard` on a
  machine of your own keeps that trust in-house.
- The Shell tab beside an agent is a shell of the server user's own, in the
  agent's folder (on Linux the folder the agent's session holds open;
  elsewhere by its path, checked as the shell starts): the workbench
  token's alone. A share link of any role, a run's link, a host or an
  agent never reaches it or learns that it runs. It ends with the agent's
  session, at the server's stop and at `exit`, as a closed terminal ends:
  its jobs get the hang-up, and one that ignores it (`nohup`, `disown`)
  goes on. The shell keeps its own history file as any terminal of yours
  does; Conductor records nothing of what is typed or printed in it.
- Editing the catalog is as powerful as the server user. An admin can add or
  replace any agent, built-in and configured ones included, with any argv and
  env, and it runs as the user running `conductor serve`; `disableDefaults` or
  a curated `catalog` does not limit what the **Agents** page can add. Env
  values saved from the UI, secrets included, are stored in `catalog.json`
  (mode 0600) in the data directory. The file viewer of a server session never
  serves that directory, the config file or the catalog file, nor an editor or
  backup copy beside those two (a hosted session refuses the same files of the
  server on its machine, see the Files tab): any file there whose name contains theirs,
  ignoring case (`conductor.json.bak`, `conductor.json~`,
  `.conductor.json.swp`, `#conductor.json#`), but agents run as the same user
  and can read them.
  Changing a built-in or configured agent stores the form's command, cwd, icon,
  adapter and signal in full; only the env values left unchanged follow the
  original, so a secret rotated in the config file reaches the agent at the
  next start, while a value set on the Agents page is stored in `catalog.json`.
- Conductor's git in a project's folder trusts that folder, as your own git
  does: a program that can write in the folder while Conductor works there
  is outside what Conductor defends. A new folder's first commit is made by
  your own git there, with your settings, hooks and filters.
- Server sessions run with an allowlisted environment and a working directory
  under `allowedRoots`. Hosted sessions run as you, with your environment.
- Yolo launches agents without their permission prompts, as the user running
  `conductor serve`, and Codex's recipe turns its sandbox off too: it removes
  the agent's own questions, so turn it on only where you would let an agent
  act as you unasked.
  Recipes are catalog data, held to the catalog's limits, passed as arguments
  and through the filtered environment. An agent session id that Resume passes
  to an agent must match its agent's `idPattern` and begin with a letter or a
  digit, so it can never read as a flag, and goes in as one argument.
- Terminal output is not persisted. Sessions and links live in memory and are
  lost on restart; hosted sessions reconnect and resume while the server is up.
  A switchyard is the exception for links: it keeps the ones it mints for
  hosts that register under an instance (every Conductor and `conductor host`
  does) in `links/` of its data directory, the token's hash and never the
  token, so a restart loses none; until the host registers again (under the
  same session id) a join answers that the machine is not connected. A host
  that has gone finds its links when it comes back within seven days (a
  connected host keeps them however long it stays), unless, for an open
  host, another host of its address needed their places once it had been
  gone five minutes.
- WebRTC needs UDP between the browser and the host; otherwise the relay is
  used automatically. No TURN credential minting yet.
- Share links outside a trusted network over TLS only: the `tls` listener
  with a certificate from Let's Encrypt (or your own), or a reverse proxy
  that terminates TLS. Plain http is never mapped on the router or
  advertised on the public address.

## Development

```bash
make run        # Go API on :8080 with --dev (CORS and origins for localhost:3000)
make web-dev    # Nuxt dev server on :3000 proxying /api and /ws to :8080
make test       # go test ./... (make test-race adds the race detector: for a change to concurrent code)
make lint       # gofmt + go vet
npm --prefix web run typecheck && npm --prefix web test
make test-e2e   # builds bin/conductor, then the Playwright suite (web/e2e) against a stub agent
```
The end-to-end suite starts its own server with its own home, data directory
and port, and a catalog whose `claude` and `codex` are a stub script; its
live test, which drives the real `claude` and `codex` with a tiny prompt,
runs only with `CONDUCTOR_E2E_LIVE=1` and both on the `PATH`.


If the Nuxt dev proxy does not upgrade WebSockets in your setup, run the dev
server with `NUXT_PUBLIC_API_BASE=http://localhost:8080`.
`make web-dev` proxies to `CONDUCTOR_DEV_API` (a loopback host and port)
when it is set, and the dev build loads the preview bridge named in
`CONDUCTOR_PREVIEW_BRIDGE`; the built app never does.

The repository's own `conductor.manifest.json` serves Conductor in a tree of
a managed run whose crew reads its manifest from the file: a server of the
tree's own on the loopback (`go run ./cmd/conductor serve --dev --token-env
CONDUCTOR_TREE_SECRET`, its data under the tree's state directory,
publishing nothing) and the web app's dev server proxying to it, which run
once the agent asks for them or Open in Conductor does, so that it previews
the app as the agent changes it, and a capture of it
names the Vue component's file.

The wire protocol is documented in [docs/protocol.md](docs/protocol.md), the
architecture in [docs/architecture.md](docs/architecture.md), the brand in
[docs/design/brand.md](docs/design/brand.md), and the design system, its
rules and their checks, in [docs/design/system.md](docs/design/system.md).
A `Dockerfile` builds a server
image without agent CLIs; install them in a derived image or use `conductor host`.
The image keeps its data directory on the `/var/lib/conductor` volume. Give it
`CONDUCTOR_WORKBENCH_TOKEN` (`docker run -e`), or read the token it generates
from that volume: `docker exec <container> cat /var/lib/conductor/workbench-token`.

---

<a href="https://rocksolidlabs.io"><img src="web/public/sponsor/rocksolidlabs-logo.png" alt="RockSolid Labs" height="20"></a>

Sponsored and maintained by [RockSolid Labs](https://rocksolidlabs.io).
Open source under the [Apache License 2.0](LICENSE); see [NOTICE](NOTICE)
for the marks. © 2026 the Conductor Authors and RockSolid Labs, Inc. The
software it includes, each under its own licence, is listed with those
licences in [THIRD_PARTY_NOTICES](THIRD_PARTY_NOTICES): every server serves
it at `/third-party-notices.txt` (Settings → The app links it), and the
desktop packages and the image carry it.
