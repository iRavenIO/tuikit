# tuikit

The shared core of caltui, contui, mailtui, amtui and watui.

| Package | What it is |
|---|---|
| `account` | the accounts every tool shares (`~/.config/tui/accounts`) |
| `auth` | iCloud app-specific passwords and Google's browser sign-in, kept in the keychain |
| `dav` | a CalDAV and CardDAV client |
| `davcache` | a local cache of collections with an outbox and sync |
| `davtest` | an in-memory CalDAV and CardDAV server for tests |
| `cmdline` | the `:` command line: menu, hints, history |
| `ui` | a cell canvas with colours, right-to-left text and wrapping |
| `cli`, `clip`, `fsx` | flags anywhere, the clipboard, atomic files and locks |

## License

MIT
