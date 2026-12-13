# flatmaint

Weekly Flatpak maintenance for Arch: update every installation, remove unused
runtimes, and optionally silence the KDE Discover update notifier.

It is the companion to keeping Arch itself updated with `pacman`; Flatpak and
pacman are separate update streams and this tool only touches Flatpak.

## Why this exists: the ArtCraft / Gridcraft case

The pattern that triggered this tool shows up on Arch with the ArtCraft
Launcher:

- **ArtCraft Launcher** is installed from its `.flatpak` bundle. It lands in the
  **system** installation (`/var/lib/flatpak`).
- **Gridcraft** is installed *from inside the launcher*. It lands in the
  **user** installation (`~/.local/share/flatpak`).
- The result is two separate Flatpak stores. Each keeps its own freedesktop
  runtime (26.08 for the launcher, 25.08 for the game), and Discover lists
  updates from both.

That is not an accident of one machine. In the launcher's public source
(inspected at commit [`de9c273`][craft-src]):

- Its Linux strategy is to use "the app's official release package, where your
  system normally keeps applications": `.deb` via apt, `.rpm` via dnf/zypper,
  and **Flatpak when those are not available** ([launcher README][craft-readme]).
  Arch has no `.deb`/`.rpm`, so the Flatpak path is used.
- A **fresh** Flatpak bundle install defaults to **user scope**:

  ```rust
  // crates/native/src/install.rs
  let scope = installation.map_or_else(|| "--user".to_string(), |name| {
      crate::packages::flatpak_scope(Some(name))
  });
  process::flatpak_command()
      .args(["install", &scope, "-y", "--noninteractive", "--reinstall", "--bundle"])
  ```

  `installation` is only `Some(...)` when an existing app is being updated, so
  a new game goes to the user store and later updates preserve that scope
  ([source][craft-install]).
- The launcher is itself sandboxed, so it runs the host's `flatpak` through
  `flatpak-spawn --host` ([process.rs][craft-process]); the manifest grants
  `--talk-name=org.freedesktop.Flatpak` for exactly that. Installing
  system-wide would need an admin prompt the sandbox cannot provide, so user
  scope is the path of least resistance.
- Its Flatpak manifest even calls `flatpak-spawn --host` a limitation and
  recommends the AppImage/`.deb`/`.rpm` builds on Linux ([manifest][craft-manifest]).
  On Arch, choosing the Flatpak build is what produces the mixed installs.

`flatmaint` does **not** merge the two stores: Flatpak has no "move an app"
command, so merging means uninstalling and reinstalling the bundles into one
scope. What it does is keep every installation updated, prune unused runtimes,
and make the overlap visible with `flatmaint status`.

[craft-src]: https://github.com/storytold/craft-launcher/tree/de9c273300c315be39caf2cccabe9d59a9b82e60
[craft-readme]: https://github.com/storytold/craft-launcher/blob/de9c273300c315be39caf2cccabe9d59a9b82e60/README.md#L128
[craft-install]: https://github.com/storytold/craft-launcher/blob/de9c273300c315be39caf2cccabe9d59a9b82e60/crates/native/src/install.rs#L1815
[craft-process]: https://github.com/storytold/craft-launcher/blob/de9c273300c315be39caf2cccabe9d59a9b82e60/crates/native/src/process.rs#L470
[craft-manifest]: https://github.com/storytold/craft-launcher/blob/de9c273300c315be39caf2cccabe9d59a9b82e60/packaging/linux/flatpak/ai.storyteller.artcraft-launcher.yml#L40

## What it does

When run as root (the systemd timer does this):

1. `flatpak update --system --noninteractive`
2. for each human user with `~/.local/share/flatpak`:
   `runuser -u USER -- env HOME=... flatpak update --user --noninteractive`
3. `flatpak uninstall --unused --{system,user} --noninteractive`

When run as a normal user it only touches that user's installation.

`flatmaint status` shows apps/runtimes per installation and flags refs that
exist in more than one installation (the "launcher installed a game in user
scope" situation).

`flatmaint mask-discover` disables the Discover update notifier for the
current user (XDG autostart override + `systemctl --user mask`). Discover still
works when opened; only the background notifications stop.

## Install

```sh
git clone https://github.com/soda92/flatmaint.git
cd flatmaint
makepkg -si

sudo systemctl enable --now flatmaint.timer
```

The timer runs weekly with a randomized delay and catches up after downtime.

## Usage

```sh
flatmaint status                 # inspect installations and duplicates
flatmaint update --dry-run       # see what would happen
sudo flatmaint update            # system + all users, then clean
flatmaint update                 # current user only
flatmaint mask-discover          # stop Discover update popups
flatmaint unmask-discover        # bring them back
```

Options: `--scope all|system|user`, `--only-user NAME`, `--no-clean`,
`--dry-run`, `--verbose`.

## Reusing on another machine

Both machines are x86_64 Arch, so build once and copy the package:

```sh
scp flatmaint-0.1.0-1-x86_64.pkg.tar.zst otherhost:/tmp/
ssh otherhost 'sudo pacman -U --noconfirm /tmp/flatmaint-0.1.0-1-x86_64.pkg.tar.zst'
ssh otherhost 'sudo systemctl enable --now flatmaint.timer'
```

Then, as the desktop user on that machine:

```sh
flatmaint status
flatmaint mask-discover
```

## Notes

- Users without a per-user Flatpak installation are skipped.
- No network access beyond what `flatpak` itself performs.
