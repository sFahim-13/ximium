# Changes

## 1.2.0

Ximium now runs on Linux and Mac as well.

- **Linux.** A .deb for Ubuntu, Debian and Mint, a .rpm for Fedora and openSUSE,
  and a .tar.gz for others such as Arch. For Intel, AMD and ARM processors.
- **Mac.** One app for Apple and Intel processors, macOS 13 or newer.
- Finds the packages of the system there too: apt, dnf, pacman, zypper, Flatpak,
  Snap, AppImages and Homebrew, next to npm, pip, uv and the others.
- Installs about 50 tools with one click on Linux and 60 on a Mac. The files come
  from their makers and are checked before they are used. Homebrew is not needed.
- Updates packages of the system all together, so the password is asked for once.
- Shows models of an Ollama that runs as a service of its own.
- The name and the site of XIM are in the settings and at the foot of the list.

Better on Windows as well:

- **Your chats are safe.** Open WebUI keeps chats and Langflow keeps flows inside
  their own program folder, so an uninstall took them along. Ximium now moves
  them out first and uses them again after the next install.
- Installs n8n with the newest Node.js without a compiler, and Langflow again.
- Langflow's newest version does not start without a login. Ximium makes one with
  a random password and shows it in the details.
- Opens the right page of a Docker container that has several ports.
- Removes programs that winget has only unpacked, such as Codex or FFmpeg, without
  waiting for an answer in a second window.
- Removes Claude Code and the copies of Python that uv has fetched.

On a Mac the first start has to be allowed once, because Ximium has no paid Apple
certificate yet: open it, close the message, then choose "Open Anyway" in System
Settings under Privacy & Security. On Windows, choose "More info" and then "Run
anyway" if it warns.

`SHA256SUMS` holds the checksums of all files.

## 1.1.1

The first version for everyone.

- Finds services, coding agents, MCP servers, local models, packages, runtimes
  and programs on a Windows PC and shows them in one list.
- Starts and stops n8n, Ollama, ComfyUI, Open WebUI and others.
- Installs more than 60 tools with one click, and updates and removes them.
- Shows models that lie on the disk more than once.
- Keeps the graphics card free with GPU hold, which is on from the start.

The setup is not signed yet, so Windows may warn at the first start. Choose
"More info" and then "Run anyway".
