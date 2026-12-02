# Web server: vision (#62)

What the Far Horizons web server is for and how it should work, as the owner set
it out on 2026-12-01. This is an edited copy of that proposal: the illustrative
screen sketches are left out (`docs/mockups` has the screens), section 12 is
rewritten to match two decisions made after the proposal was written, and the
Game data row in section 5 follows a third. Epic #62 breaks the work into issues
by the six milestones in section 13.
`docs/web-data-map.md` maps each page to the engine data it needs.

**Decisions that override the original proposal**

- **One store.** The proposal kept engine data in a game filesystem and used
  SQLite only for the hosting application. Decided instead: one SQLite store
  holds everything, including every game's state and every turn of every game.
- **No command line for running a game.** With the server, games are created,
  run and played through the website. Retiring the game-running commands and
  the JSON and binary stores is #102, after the server is accepted.
- **Server-rendered pages.** `html/template` and htmx, with no React app, no
  front-end build step and no JSON API (see #62).
- **No import or export of command-line games** (decided 2026-12-02). A game
  that was run from the command line is never brought onto the server, and a
  server game is never exported to one. The proposal's game data page had
  "Export, import, checkpoints and recovery"; #99 keeps the downloads of
  orders and processing logs, checkpoints and recovery.

## The goal

A multi-game hosting platform with three workspaces in one application:

- **Administration:** managing the server, accounts, access and operational
  health.
- **Game management:** running Far Horizons games through their whole
  lifecycle, replacing the gamemaster's command-line workflow.
- **Playing Far Horizons:** an interactive replacement for the ASCII turn
  report, with the emphasis on exploration, assets and decisions.

The workspaces share authentication, navigation and common components. One
person can administer the server, run one game and play in another with the
same account.

There is a difference between a website that exposes the Far Horizons engine
and one that makes Far Horizons easier to play. The second is the goal.

## 1. Roles and permissions

An account does not have a single role. Roles are additive, and some are scoped
to one game.

| Role | Scope | Responsibility |
|---|---|---|
| Administrator | Server | Accounts, permissions, server operations |
| Gamemaster | Server | Permission to create games |
| Game manager | One game | Full control over that game |
| Account holder | Server | Access to the website and invitations |
| Player | One game | Control of an assigned species |
| Visitor | Public | Sign in, accept invitations, read rules |

Game manager is an internal authorization distinction. The pages call them
gamemasters. A gamemaster who creates a game becomes its game manager. A game
can have several gamemasters and can be transferred to another gamemaster.

| Operation | Admin | GM of game | Player |
|---|---|---|---|
| Invite accounts | ✓ | — | — |
| Initiate password resets | ✓ | — | — |
| Disable accounts | ✓ | — | — |
| Grant gamemaster privileges | ✓ | — | — |
| Create games | ✓ | ✓ | — |
| Configure game | — | ✓ | — |
| Generate galaxy | — | ✓ | — |
| Invite accounts into game | — | ✓ | — |
| Activate/deactivate players | — | ✓ | — |
| Process turns | — | ✓ | — |
| Review unreleased results | — | ✓ | — |
| Release turns | — | ✓ | — |
| End/delete game | — | ✓ | — |
| View complete galaxy | — | ✓ | — |
| View species-specific knowledge | — | ✓ | ✓ |
| Submit orders | — | — | ✓ |

- Administrators do not get gameplay privileges automatically. An administrator
  can manage a game by becoming its gamemaster, and that action is recorded.
- Nobody is both a gamemaster and an active player in the same game.

## 2. Site structure

The site is organised around games, not accounts or files.

After signing in, the account holder sees a dashboard with their games (My
games), the games they manage, pending game invitations, and administration if
they have that privilege. Once they select a game, the navigation changes to
that game and their role in it. Nobody has to sign out and sign in again as a
different kind of user.

## 3. Public and account pages

Far Horizons does not need an elaborate public site.

| Page | Purpose |
|---|---|
| Home | Introduce Far Horizons |
| About | History, features and credits |
| Rules | Searchable HTML game manual |
| Sign in | Username and password |
| Accept invitation | Create an invited account |
| Reset password | Redeem a password reset link |
| Dashboard | Games, invitations and outstanding actions |
| Account settings | Display name, optional email, password |
| Security | Active sessions and sign-out controls |
| Game invitations | Accept or decline game invitations |

There is no public registration page.

### Account invitations

- Usernames are the login identifier, not email addresses.
- An administrator invites an account with an optional username, an optional
  email, its privileges (standard account or gamemaster) and an expiry
  (7 days), and gets a link to send by Mailgun or to copy into a Discord
  message.
- The recipient follows the link, chooses a username if none was assigned, sets
  a password and activates the account.
- Email is an optional way to deliver a link, not an account requirement.
- Password recovery works the same way: an administrator generates a
  short-lived reset link and emails it or sends it privately. The administrator
  never sets or sees the password.
- Invitation and reset tokens are single-use, revocable, securely generated,
  stored as hashes, and expire by themselves. A password reset ends existing
  sessions.
- **Account invitations and game invitations are separate things.** An account
  is created once, however many games its owner joins.

## 4. Administrator workspace

The administrator is the hosting service's operator.

| Page | Functions |
|---|---|
| Dashboard | Account counts, game counts, failed jobs, server status |
| Accounts | Search, filter, invite, disable and reactivate |
| Account details | Roles, memberships, sessions, password reset |
| Invitations | Pending, redeemed, revoked and expired invitations |
| Games | Server-wide inventory of games and gamemasters |
| Gamemasters | Grant/revoke privileges, transfer game management |
| Jobs | Running and failed background operations |
| Backups | Backup inventory and recovery status |
| Audit log | Administrative and security events |
| Server settings | Mailgun, storage, engine configuration |

The administrator should be able to find problems without understanding Far
Horizons gameplay. They might know that a game failed during turn processing
and is using disk space, without needing to see a player's fleet.

## 5. Gamemaster workspace

Here the web server replaces the command line; it does not sit beside it.

| Page | Functions |
|---|---|
| Managed games | List, create and resume managing games |
| Game dashboard | Current turn, deadlines, outstanding orders, next action |
| Configuration | Game name, description, parameters, schedule |
| Galaxy | Complete interactive galactic map |
| Star system details | Stars, planets, species, colonies and ships |
| Players | Invitations, participation and activation status |
| Species details | Complete view of a species and its assets |
| Orders | Review, download, replace and validate submitted orders |
| Turn processing | Execute, monitor and rerun a turn |
| Turn review | Inspect unpublished results |
| Turn history | Previous processing runs and released turns |
| Statistics | Species comparisons and historical trends |
| Game data | Orders and processing-log downloads, checkpoints and recovery |
| Game settings | End, archive or delete a game |

### Creating a game

Game creation is a guided process, and the gamemaster can return to any
unfinished step during turn zero.

1. **Game identity.** Name, description, house rules and expected turn
   frequency.
2. **Galaxy configuration.** Species capacity, number of stars, radius, density
   and random seed.
3. **Generate galaxy.** Generate and inspect the galaxy. Regenerate if
   unsatisfactory.
4. **Recruit players.** Invite existing accounts, monitor responses and collect
   species configurations.
5. **Initialize species.** Assign home systems and inspect starting positions.
6. **Review initial conditions.** Inspect the populated galaxy and generate
   initial reports.
7. **Launch game.** Close recruitment, release turn-zero reports and open
   orders for turn one.

The game exists as soon as the first step is completed. The gamemaster can
spend weeks recruiting players without keeping a wizard open or starting over.

### The gamemaster's dashboard

The dashboard shows the turn, the deadline and the game's state; counts of
active species, orders received and order errors; a readiness table (species,
orders, validation); and the next action, such as "Close orders and begin turn
processing". It answers four questions at once:

- Who has submitted orders?
- Are there problems with those orders?
- Is the game ready to process?
- What do I need to do next?

A gamemaster should rarely need to leave this page during a routine turn.

## 6. The turn lifecycle

The most important architectural decision in the server:

**Processing a turn and releasing a turn are separate operations.**

Players must never see partly processed results, and a gamemaster must be able
to discard a processing run without affecting the live game.

### Turn processing

The engine's phases are visible to the gamemaster, though the default is to run
them all. The proposal's sample run lists: create working copy, advance engine
turn counter, update locations, combat, pre-departure, jump, production,
post-arrival, update locations, strike combat, finish, generate reports,
generate statistics, build web reports.

The gamemaster can inspect each step's output, errors, exit status, execution
time and random seed. Keeping the seed used for each step makes a run
reproducible.

### Turn review

| Section | Contents |
|---|---|
| Processing summary | Errors, warnings and execution status |
| Order results | Rejected or unsuccessful orders |
| Species changes | Economic, technological and military changes |
| Ship changes | New, destroyed and damaged ships |
| Colony changes | Established, lost or modified colonies |
| Galactic map | Updated complete game state |
| Player reports | Preview exactly what each player will receive |
| Release checklist | Confirm all required artifacts were generated |

The gamemaster then has three choices: release the results, discard the run and
correct something, or discard the run and reopen orders. A turn is never
released automatically, even when processing succeeds.

## 7. Galaxy visualization

Potentially one of the largest improvements over the existing game. There is
**one reusable galaxy viewer**, given different information for gamemasters and
for players.

Start with orthographic projections, not a rotatable 3D galaxy. A 2D projection
with depth controls is often more useful for planning movement.

### Gamemaster map

| Feature | Purpose |
|---|---|
| XY, XZ and YZ projections | Understand the three-dimensional galaxy |
| Depth filtering | Reduce overlapping stars |
| Species overlays | Show galactic distribution |
| Home-system markers | Evaluate starting positions |
| Colony markers | Examine expansion |
| Ship positions | Examine military and exploration activity |
| Wormhole connections | Understand special travel routes |
| Distance measurement | Evaluate separation between systems |
| System inspector | Examine planets and their characteristics |
| Home-system spacing | Evaluate fairness during setup |
| Search | Find a system, species, colony or ship |

During galaxy creation the gamemaster can inspect the distribution of potential
home systems before committing to a galaxy.

### Player map

The same viewer is the player's strategic atlas: their own assets, known
systems, explored planets, known wormholes, reported alien encounters, and
other information they have legitimately acquired.

A security requirement: the player must never receive the complete galaxy
dataset and rely on JavaScript to hide confidential information. **The server
generates a species-specific view.**

## 8. Player workspace

The player interface should not look like a website with a set of downloadable
files. It should feel like a strategy game's information interface. The
traditional turn report stays available, and its contents become navigable,
searchable and cross-referenced.

| Page | Contents |
|---|---|
| Overview | Species summary and latest turn highlights |
| Turn report | Complete report and event log |
| Galaxy | Interactive map of known space |
| Star systems | Searchable catalog of known systems |
| System details | Known planets, ships and colonies |
| Planets | Catalog of surveyed planets |
| Colonies | All owned populated planets |
| Colony details | Production, population, infrastructure and inventory |
| Starships | All owned ships |
| Starship details | Location, type, status, cargo and capabilities |
| Technology | Technology levels and economic information |
| Inventory | Resources and items across owned assets |
| Intelligence | Known species and reported encounters |
| Diplomacy | Relations and received messages |
| Orders | Compose, validate, upload and submit |
| Turn history | Browse previously released reports |
| Rules | Searchable game documentation |

- **Overview.** Species and government; counts of colonies, starships, economic
  units and explored systems, each with its change this turn; turn highlights;
  and the next orders with their due date and whether they are submitted. It is
  not meant to hold everything. It helps the player decide what to investigate.
- **Asset catalogs.** Far Horizons is a complex information-management game.
  Players sort and filter their assets instead of reading hundreds of lines of
  text.
- **Cross-links.** Every ship, colony, system and planet is cross-linked. From a
  ship's page the player follows its location to the star system, examines the
  planets there and sees other known assets at that location. This alone makes
  the web interface considerably more useful than the ASCII reports.

### Exploration and intelligence

| Information | Meaning |
|---|---|
| Owned assets | Authoritative state as of the last released turn |
| Observations | Information acquired during a particular turn |
| Unknown information | Information the player has not acquired |

A player who observed an alien ship three turns ago does not necessarily know
where it is today. The intelligence pages keep when information was acquired,
where the rules permit it: a system "last surveyed turn 8", an "unidentified
ship observed during turn 6, current location unknown". This is a more
interesting fog of war than hiding parts of the map.

## 9. Order submission

Order submission is part of the minimum viable server. Do not try to replace
the Far Horizons order language with graphical forms at first; that would be an
enormous undertaking. Provide a browser text editor with:

- upload, download and copy/paste;
- saved drafts and previously submitted revisions;
- monospaced text and line numbers;
- syntax checking where the engine supports it;
- explicit submission and withdrawal;
- an unambiguous submission receipt;
- an order template generated from the player's assets.

Later, context-sensitive order builders can be added: a player inspecting a
ship clicks a Jump action and a correctly formatted order is inserted into the
draft. The generated text remains the player's actual orders, and the engine
does not change.

## 10. Game and player states

Explicit state machines, not collections of loosely related flags.

| Game state | Meaning |
|---|---|
| Setup | Turn zero, game being configured |
| Recruiting | Accounts can accept game invitations |
| Active | Game launched and running turns |
| Paused | Temporarily suspended |
| Ended | No further turns will be processed |
| Archived | Retained for historical browsing |
| Deleted | Pending or completed removal |

Recruiting is a phase of setup, not a different numbered turn.

| Player state | Meaning |
|---|---|
| Invited | Game invitation issued |
| Accepted | Account has accepted |
| Configuring | Species information being completed |
| Ready | Configuration approved |
| Active | Participating in the game |
| Inactive | No longer submitting orders |
| Withdrawn | Left before the game launched |

Deactivating a player must not delete their species, colonies or ships. The
gamemaster can reactivate a player or transfer control of an existing species
to another account. That is different from introducing a new species after
turn zero. How an inactive species behaves during processing is governed by the
engine and the gamemaster's policy for the game.

## 11. Historical turns

Browsing historical turns is not required at first, but the storage is designed
around them from the beginning, because they solve several other problems.

A game holds its initial conditions (turn 0), each released turn, and one
working turn. The working turn holds the submitted orders, the processing runs
and the candidate results. **Released snapshots are immutable. Working data is
isolated from published data.**

Each completed turn keeps the engine state, submitted orders, original reports,
structured web reports, processing logs, random seeds and engine version. That
gives recovery points, reproducibility, auditability and the basis for
historical browsing. With the snapshots in place a turn selector is easy to
add. The expensive part is reconstructing history that was never saved.

## 12. Server architecture

This section departs from the original proposal; see the decisions at the top.

Go, SQLite and a small Linux deployment, kept conventional. No microservices.

| Component | Responsibility |
|---|---|
| Web server | HTTP, authentication, authorization and rendering (`fh serve`) |
| The store | One SQLite database: accounts, roles, invitations, games, memberships, jobs, and every game's state, turns, orders and reports |
| Far Horizons engine | Authoritative game mechanics, running in-process |
| Job runner | Manage generation and turn-processing jobs |
| Report builder | Generate structured, species-specific views |
| Mailgun | Invitations and password resets |
| Caddy | HTTPS and reverse proxy |

### Structured player reports

Likely the hardest part of the project. The ASCII report holds more than
current game state: it also carries events, observations, attempted actions and
information about other species.

- Extend the engine's reporting to produce structured player reports beside the
  original ASCII ones.
- Do not rely permanently on parsing ASCII reports into structured data. It may
  do for a prototype, but it ties the site to report formatting.
- The report generator already embodies much of the game's information
  disclosure policy. **The web server must not independently reinvent Far
  Horizons' fog-of-war rules.**

## 13. Roadmap

Six milestones, each delivering something usable.

| | Milestone | Contents | Finish line |
|---|---|---|---|
| 1 | Account and server management | Invitation-only authentication, roles, administrator pages, optional email, manual password resets and account dashboard | An administrator can invite a gamemaster and a player entirely through Discord |
| 2 | Game creation and recruitment | Game configuration, galaxy generation, invitations, species setup and turn-zero initialization | A gamemaster can create and launch a game without using a terminal |
| 3 | Complete turn lifecycle | Orders, processing, review, discard, rerun, release and advance. Players download their traditional reports | An entire Far Horizons game can be run through the website |
| 4 | Interactive galaxy | Galaxy projections, system inspectors, distance measurement and GM overlays | The gamemaster can explore and evaluate a generated galaxy visually |
| 5 | Interactive player reports | Species dashboard, colonies, ships, known planets, technology, intelligence and player galaxy | A player no longer needs to read the ASCII report to play |
| 6 | Quality-of-life improvements | Historical browsing, turn comparisons, graphical order assistance, economic trends and advanced intelligence tools | The web client is substantially more useful than the original PBeM experience |

## 14. Left out of the first release

Public registration, OAuth, automated diplomacy, built-in chat, email
notifications for turns, graphical fleet movement, a complete graphical order
editor, automatic turn scheduling, and automatic turn release.

Discord already solves many of the community's communication problems. There
is little reason to rebuild it inside Far Horizons.

## 15. Decisions still to be made

The proposal's recommendations are provisional, not settled requirements. The
last column says what the issues of #62 currently assume.

| Question | Recommendation | In the issues |
|---|---|---|
| Can an account control multiple species in one game? | No, by default | No (#85) |
| Can a game have multiple GMs? | Yes | Yes (#84) |
| Can a GM play in their own game? | No | No (#84, #85) |
| Can players discover games without invitations? | Optional read-only game directory | Not planned |
| Can players replace submitted orders? | Yes, until orders are locked | Yes (#93) |
| Can players join after turn zero? | Only by taking over an existing species, subject to GM approval | As recommended (#85) |
| Can released turns be rolled back? | Exceptional, audited GM operation | A checkpoint restore (#96, #99) |
| What happens to inactive species? | Configurable policy, consistent with engine behavior | Open (#85) |
| Can ended games reveal the entire galaxy? | Optional GM-controlled declassification | Not planned |
| Are finished games retained? | Yes, until explicitly deleted | Yes (#84) |
| Should email be required? | No | No (#79) |
| Should the original reports be retained? | Always | Always (#96) |

## The larger opportunity

Far Horizons suits this approach because it is already a rich simulation. No
new game mechanics are needed to improve the experience.

A player receives a new turn, opens the dashboard, notices that a scout has
found a promising planet, examines it in the galactic atlas, compares it with
their existing colonies, checks which transports are available, and writes
their orders. All of that is possible in the existing game. It is just
cumbersome.

**The ideal Far Horizons web server is an interactive strategic atlas and
command center built around the existing turn-based simulation.** For
gamemasters it removes the operational burden of running a game. For players it
removes much of the clerical burden of playing one. Neither requires giving up
what makes Far Horizons Far Horizons.
