# Changelog

## 0.9.7

- Banned tab: the dates now choose when players were banned, not when you played with them. "This year" shows everyone banned this year, whenever you met them. The count of banned players follows.

## 0.9.6

- Game bans show as soon as they're noticed, like VAC bans. They used to wait 30 days, because we thought Steam reported competitive cooldowns as game bans. It doesn't.
- Point at a ban badge to see what Steam says about the ban, and what it doesn't: it never says which game a ban is from.
- You're notified when a player you played with is unbanned.
- The Banned tab can also show the players unbanned since: turn on Show unbanned.
- The status at the top says "Up to date" again, instead of only a check mark, and has a word or two whenever an icon alone isn't clear.

## 0.9.5

- A round's events: open a round in a match and choose Events for everything that happened in it. Kills with how they came about, damage that didn't kill, flashes and who they blinded, and the bomb.
- Point at a kill in a round to see where the hits landed, how the shooter was moving, and who had blinded the target.
- Flash assists show the game's own icon in a round's kills.
- The status at the top is now a set of icons with their progress: demos downloading, demos being parsed, and your Steam history. Click it for the details, your latest downloads, looking for new matches right away, and pausing.
- A new version of the app gets its own button at the top, which installs it.
- Settings is now the gear at the top right.
- In a small window, a long status no longer pushes Settings out of view.

## 0.9.4

- Compare has a new overview: four cards with the numbers that matter most, on one screen.
- New in it: MMR Delta, deaths per round, multi-kill rounds, opening duels won, clutches won, enemies flashed, and how far into the round a player gets their first kill and dies.
- Players to compare are now one row, with a menu to add more.
- Colors say more: with two players only the better number is green, and numbers that read the same aren't colored.
- The Premier tier averages load faster when the app opens.

## 0.9.3

- A new first-time setup: only your demos and who you are, with no Steam account needed. Everything from Steam is an optional extra after that.
- The setup answers "is it safe?", and each Steam step says what it's used for and what to know first.
- The Steam login's QR code is dark on white, so phones read it more easily.

## 0.9.2

- TFParser is now called TopFrag Stats. Your stats, settings and Steam login stay as they are.
- It's open source, under the GNU GPL version 3: github.com/jonasfs/topfrag-stats

## 0.9.1

- Going from round to round in a match no longer flickers.
- A round's kills fit on one line each: no more names over the table or missing.
- Duels & trades: it's clear which columns belong to Openings, Trade kills, Traded deaths and Isolated.
- Players whose name can't be seen show as "(invisible name)" in a match.

## 0.9.0

The first public version, a beta.

- Reads your CS2 and CS:GO demos, and downloads the demos of your new matches if you want.
- Match pages: scoreboard, rounds, weapons, utility, duels and trades, clutches and aim.
- Your profile: stats, maps, weapons, teammates, activity and Premier rating over time.
- Compare yourself with other players and with the average of your Premier rating.
- Your old matches from Steam, years after their demos are gone.
- Tells you when someone you played with gets banned.
