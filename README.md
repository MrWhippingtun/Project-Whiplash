# WHIPLASH

A free 2D fighting game with online play, built on the open-source [Ikemen GO](https://github.com/ikemen-engine/Ikemen-GO) engine.

## Download

Get the newest version from the **[Releases page](../../releases/latest)**.

- **PC (Windows):** download `WHIPLASH-PC.zip`, extract it, open `WHIPLASH.exe`.

Both players need the same version to play online.

## Controls (PC)

Move with **W A S D**. Punch with **U I O**, kick with **J K L**. **Enter** is Start. **T** opens chat in online matches. Controllers and the mouse work in menus. Change keys in Settings.

## Online

Make an account first (ACCOUNT in the menu). There is no password recovery.

- **There are no built-in fighters.** Add at least one character of your own to play, online or offline.
- Every online mode shows both players' characters. Pick any of them; only the ones you picked are sent, and nothing at all if you both have them. Big downloads come with a warm-up fight.
- **King of the Hill:** up to eight people, winner stays.
- **Overdrive:** getting hit fills three bars at the bottom of the screen, and hitting your opponent fills them a little. When all three are full, press E (LB on a controller). It breaks you out of any attack, and for 15 seconds your power refills fast and you slowly heal.
- **2V2:** two to four people in one fight. Everybody can change their teammate in the room, and bots fill the empty places (also when somebody leaves).
- **Tag Team:** two fighters a side. Press Q (LT on a controller) to call your teammate in. Play against another player, or team up with one against bots.
- **2v2 vs bots:** you and another player against two computer fighters.
- **Boss Battle:** one fight against a random character either of you owns, with extra health. Alone offline, or two against one online.
- **Random Match:** fight anyone who is also looking, no rating.
- **Friends:** add people by username, then invite them. They get a pop-up and join with one button.
- **View characters:** pick an online friend to see what they have, and save one to your game.

## Adding characters

Drop the character's folder (or its .zip) into `chars`. That's it: choose **PLAY OFFLINE** and it's there. Stages go in `stages`.

Turn on *Save Friends' Characters* in the game settings to keep the ones you fight.

## Adding a mod to the in-game mod page (project owner)

Upload the mod's zip to a release, then add it to `mods/index.json`:

```json
[{"id": "red-ninja", "name": "Red Ninja", "author": "You", "kind": "character", "size": 5242880,
  "url": "https://github.com/MrWhippingtun/Project-Whiplash/releases/download/mods/red-ninja.zip", "sha256": "..."}]
```

Only add things you made or have permission to share.

## What's in here

- `launcher/`: the WHIPLASH program (Go). Online rooms, matchmaking, character sharing, menus and balance rules.
- `.github/workflows/`: builds the PC download.

## Credits and licences

- Ikemen GO engine: MIT, see `LICENSE-ikemen-go.txt`.
- Stock art, sounds and test characters: see `LICENSE-stock-art.txt`. Kung Fu Man, his stages and the MUGEN fonts are by Elecbyte and are **non-commercial only**.
- Background scene: MrWhippingtun.
- Menu font: Oswald, SIL Open Font License, see `launcher/font_license.txt`.
