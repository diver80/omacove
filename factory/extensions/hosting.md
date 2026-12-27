---
name: Where it runs
does: is what people use, so a mistake here reaches them
kind: service
asks: yes
---
# Where it runs

OmaCove runs on its users' Macs (Homebrew cask `diver80/tap/omacove`) and Linux machines (`install.sh`), and updates itself from the
GitHub releases of `diver80/omacove`, signed with a key that lives only on the maintainer's Mac. The Android build is a prototype and is
not published.

Only the maintainer puts a change there: he bumps `mygo.json`, writes the `CHANGELOG.md` section and runs `scripts/release.sh` on his Mac
(tests, tag, build, upload, cask). Agents never tag, release, publish, run `release.sh` or touch `diver80/homebrew-tap`, and never read or
print the update key. Going back means the maintainer releasing the version before as a new version; there is no command for agents.
