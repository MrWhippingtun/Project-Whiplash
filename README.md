# WHIPLASH

A free 2D fighting game with online play, built on the open-source [Ikemen GO](https://github.com/ikemen-engine/Ikemen-GO) engine.

## Download

Get the newest version from the **[Releases page](../../releases/latest)**.

- **PC (Windows):** download `WHIPLASH-PC.zip`, extract it, open `WHIPLASH.exe`.
- **Android:** download `WHIPLASH-Android.apk` if it is listed. Early test version: offline only for now.

Both players need the same version to play online.

## Controls (PC)

Move with **W A S D**. Punch with **U I O**, kick with **J K L**. **Enter** is Start. **T** opens chat in online matches. Controllers and the mouse work in menus. Change keys in Settings.

## Online

Make an account first (ACCOUNT in the menu). There is no password recovery.

- **Ranked**, **King of the Hill** and **Friend Match** use the built-in roster. In Friend Match you can also use a custom character if you both have it.
- **2v2 Tag Team:** two players, each with a team of two.
- **Random Match:** fight anyone who is also looking, no rating.
- **Friends:** add people by username, then invite them. They get a pop-up and join with one button.
- **Custom Characters:** your friend downloads the characters you added when they join.

## Adding characters

Drop the character's folder (or its .zip) into `chars`. That's it: choose **PLAY OFFLINE** and it's there. Stages go in `stages`.

Online, everyone uses the starter fighters, so added ones never stop you from playing someone. In Friend Match you can use an added character if you both have it, and Custom Characters shares yours with your friend.

## Adding a mod to the in-game mod page (project owner)

Upload the mod's zip to a release, then add it to `mods/index.json`:

```json
[{"id": "red-ninja", "name": "Red Ninja", "author": "You", "kind": "character", "size": 5242880,
  "url": "https://github.com/MrWhippingtun/Project-Whiplash/releases/download/mods/red-ninja.zip", "sha256": "..."}]
```

Only add things you made or have permission to share.

## What's in here

- `launcher/`: the WHIPLASH program (Go). Online rooms, matchmaking, character sharing, menus and balance rules.
- `.github/workflows/`: builds the PC and Android downloads.

## Credits and licences

- Ikemen GO engine: MIT, see `LICENSE-ikemen-go.txt`.
- Stock art, sounds and test characters: see `LICENSE-stock-art.txt`. Kung Fu Man, his stages and the MUGEN fonts are by Elecbyte and are **non-commercial only**.
- Background scene: MrWhippingtun.
- Menu font: Oswald, SIL Open Font License, see `launcher/font_license.txt`.
