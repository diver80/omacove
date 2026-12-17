#!/usr/bin/env bash
# Builds OmaCove (macOS Universal, Linux amd64/arm64), publishes the signed release on
# GitHub (diver80/omacove, read by the in-app auto-updater and install.sh) and updates the
# Homebrew cask in diver80/homebrew-tap.
#
#   ./scripts/release.sh            # version from mygo.json
#
# Needs: gh (signed in as diver80) and the update signing key, either in
# MYGO_UPDATER_PRIVATE_KEY or at ~/Library/Application Support/mygo/update-keys/mygo-update.key.
# Before running: bump "version" in mygo.json and add a "## <version>" section to CHANGELOG.md.
set -euo pipefail
cd "$(dirname "$0")/.."

REPO="diver80/omacove"
TAP="diver80/homebrew-tap"
VERSION="$(python3 -c 'import json;print(json.load(open("mygo.json"))["version"])')"
TAG="v${VERSION}"
KEY_FILE="${HOME}/Library/Application Support/mygo/update-keys/mygo-update.key"

if [ -z "${MYGO_UPDATER_PRIVATE_KEY:-}" ]; then
  [ -f "${KEY_FILE}" ] || { echo "Update signing key not found: ${KEY_FILE}" >&2; exit 1; }
  MYGO_UPDATER_PRIVATE_KEY="$(cat "${KEY_FILE}")"
  export MYGO_UPDATER_PRIVATE_KEY
fi
grep -q "^## ${VERSION}" CHANGELOG.md || { echo "CHANGELOG.md has no '## ${VERSION}' section" >&2; exit 1; }
[ -z "$(git status --porcelain)" ] || { echo "Working tree not clean — commit first." >&2; exit 1; }

echo "▶ Tests"
go test ./...

echo "▶ Tag ${TAG} & push"
git rev-parse "${TAG}" >/dev/null 2>&1 || git tag -a "${TAG}" -m "Release ${TAG}"
git push github HEAD "${TAG}"

echo "▶ Build darwin/universal, linux/amd64, linux/arm64 + upload to draft release"
rm -rf build build.noindex
go tool mygo build -platform darwin/universal,linux/amd64,linux/arm64 -upload

echo "▶ Publish release ${TAG} (makes it 'latest' for the auto-updater)"
gh release edit "${TAG}" --repo "${REPO}" --draft=false --latest

DMG="build.noindex/darwin-universal/omamac-${VERSION}.dmg"
SHA="$(shasum -a 256 "${DMG}" | awk '{print $1}')"

echo "▶ Update Homebrew cask in ${TAP}"
TAP_DIR="$(mktemp -d)"
trap 'rm -rf "${TAP_DIR}"' EXIT
gh repo clone "${TAP}" "${TAP_DIR}" -- --depth=1 -q
cat > "${TAP_DIR}/Casks/omacove.rb" <<CASK
cask "omacove" do
  version "${VERSION}"
  sha256 "${SHA}"

  url "https://github.com/${REPO}/releases/download/v#{version}/omamac-#{version}.dmg"
  name "OmaCove"
  desc "Desktop widgets (Übersicht's JSX format), sidebar, launcher and Jira modules"
  homepage "https://github.com/${REPO}"

  # OmaCove updates itself from GitHub releases (signed mygo updates)
  auto_updates true
  depends_on macos: :ventura

  app "OmaCove.app"

  zap trash: [
    "~/.config/omacove",
    "~/.config/omamac",
    "~/Library/Logs/OmaCove",
    "~/Library/Preferences/de.diver80.omamac.plist",
  ]

  # OmaCove is ad-hoc signed, not notarized: drop the download quarantine so
  # Gatekeeper lets it start (Homebrew 7 removed --no-quarantine).
  postflight_steps do
    run "/usr/bin/xattr",
        args:           ["-dr", "com.apple.quarantine", "{{appdir}}/OmaCove.app"],
        writable_paths: ["OmaCove.app"],
        writable_base:  :appdir,
        must_succeed:   false
  end

  caveats <<~EOS
    OmaCove is not notarized. If macOS still blocks the first launch, run:
      xattr -dr com.apple.quarantine /Applications/OmaCove.app
  EOS
end
CASK
(
  cd "${TAP_DIR}"
  # Homebrew 7 removed --no-quarantine
  sed -i '' 's/brew install --cask --no-quarantine /brew install --cask /' README.md
  sed -i '' '/--no-quarantine/d' README.md
  # OmaMac became OmaCove: the old cask goes, and brew follows the rename
  # (`brew upgrade` moves installs of omamac to omacove).
  git rm -q --ignore-unmatch Casks/omamac.rb
  python3 - <<'PY'
import json, os
p = "cask_renames.json"
d = json.load(open(p)) if os.path.exists(p) else {}
d["omamac"] = "omacove"
open(p, "w").write(json.dumps(d, indent=2, sort_keys=True) + "\n")
PY
  sed -i '' 's#diver80/tap/omamac#diver80/tap/omacove#g; s#upgrade --cask omamac#upgrade --cask omacove#g; s#\*\*OmaMac\*\*#**OmaCove**#g' README.md
  if ! grep -q "diver80/tap/omacove" README.md; then
    cat >> README.md <<'MD'

To install **OmaCove** (desktop widgets, sidebar, launcher and Jira modules):

```bash
brew install --cask diver80/tap/omacove
```

OmaCove updates itself; `brew upgrade --cask omacove` works as well.
MD
  fi
  git add Casks/omacove.rb cask_renames.json README.md
  if git diff --staged --quiet; then
    echo "  cask already up to date"
  else
    git commit -q -m "feat: release OmaCove ${VERSION}"
    git push -q origin HEAD
    echo "  pushed Casks/omacove.rb"
  fi
)

echo "✓ OmaCove ${VERSION} released"
echo "  https://github.com/${REPO}/releases/tag/${TAG}"
echo "  brew install --cask diver80/tap/omacove"
