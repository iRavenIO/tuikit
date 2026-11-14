# tuikit and the shared standard for our tools

Tools: cnc, amtui, watui, msgtui, caltui, contui, mailtui, and the shared library tuikit.
Repos: `~/Sites/Gitlab/koushamad/<name>`. All are public and MIT, except where a rule below says otherwise.

## Every tool
- Runs on macOS (Apple Silicon and Intel) and Linux (arm64 and x86_64) as one file per platform.
- Dependencies are built in. What cannot be bundled is installed by the tool itself. Only what cannot be
  bundled legally or technically may stay external (Chrome with Widevine, a FUSE driver), and the tool says so
  plainly when it is missing.
- Never assumes Vault: keychain first, then `password_command`, an environment variable, or a 0600 file.
- Design: looks and works like Apple's own app, plus vim-style keys (`hjkl`, `gg`/`G`, `/` search, a `:` command
  line with completion and history, a complete `?` help). Fully usable by keyboard. Names, not IDs. caltui is
  the reference.
- Holds several accounts side by side (iCloud and Google). tuikit gives one shared login for all tools.
- Each tool has its own setting to tell susu about new things, and can work in the background.
- Later, all tools must also install as one package in which the person chooses the tools.

## Releases
- Push a `v*` tag (protected). GoReleaser in GitLab CI publishes the GitLab Release, the Homebrew cask
  (`koushamad/homebrew-tap`), signed deb, rpm and apk, and the AUR `-bin` package, then triggers
  `koushamad/packages`, which rebuilds https://koushamad.gitlab.io/packages and test-installs every app.
- Keys: Vault `kv/platform/packaging`. GitLab token: `kv/platform/gitlab`.
- Releases and real writes are outward actions: ask each time.

- Installing a new background service is asked separately. Installed now (systemd user): `caltui-watch`, `mailtui-watch`, `msgtui-serve`.
