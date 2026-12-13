# flatmaint

Weekly Flatpak maintenance for Arch: update every installation, remove unused
runtimes, and optionally silence the KDE Discover update notifier.

It is the companion to keeping Arch itself updated with `pacman`; Flatpak and
pacman are separate update streams and this tool only touches Flatpak.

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

- This does **not** merge two Flatpak installations. Merging requires
  reinstalling the app bundles into one scope; `flatmaint` just keeps both
  installations updated and reports the overlap.
- Users without a per-user Flatpak installation are skipped.
- No network access beyond what `flatpak` itself performs.
