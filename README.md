<div align="center">

<img src="docs/images/banner.jpg" alt="June: Let June handle it." width="100%">

**Your computer's memory, on Linux.**

An open-source, local-first AI assistant that remembers your screen and your meetings, answers from them, and uses your computer for you.

<p>
  <img alt="Go Version" src="https://img.shields.io/badge/Go-1.25+-00ADD8?style=flat-square&logo=go">
  <img alt="Platform" src="https://img.shields.io/badge/platform-Linux-0078D6?style=flat-square">
  <img alt="License" src="https://img.shields.io/badge/license-GPLv3-white?style=flat-square">
</p>

</div>

## What June does

**Remembers your screen.** June reads the window you're working in through the system's accessibility interface, and takes a screenshot only when an app won't say what's in it. Ask about it days later and the answer quotes the lines it came from.

**Takes your meeting notes.** It hears the call start, records both sides, and transcribes and separates speakers on your machine with whisper.cpp and sherpa-onnx. When the call ends you get what was decided, what was said and what you owe.

**Shows what needs you.** The Work page puts one thing in front of you at a time: a coding session that waits for an answer, something you promised in a call, a reply that is ready. Each morning brings a brief, and each evening a page on the day.

**Gets ahead of you.** June drafts replies and next steps while you are away, and reviews a pull request when you ask or send a link. Nothing is sent until you press.

**Talks back.** `Ctrl+Alt+Space` opens the bar over any app. Type, press Space to dictate, or Shift+Space for a live voice conversation. She stops when you speak.

**Drives your desktop.** It opens apps, finds the button and clicks it, checking every step, and asks before anything it can't undo.

**Stays yours.** Local-first and open source. Memory search runs on llama.cpp on your own machine. Bring the brain you already pay for: a Gemini key, or a Claude or ChatGPT subscription.

<div align="center">

**[Install](#getting-started)** · **[Architecture](docs/architecture.md)** · **[Star on GitHub](https://github.com/M-DEV-1/june)**

</div>

## Getting started

### Linux

```bash
curl -fsSL https://raw.githubusercontent.com/M-DEV-1/june/main/install.sh | bash
```

1. Run the install command. It names any system libraries that are missing, sets June to start when you log in (you can turn that off in setup or in June's settings), and opens June when it is done.
2. June walks you through setup: a brain (a Gemini API key, or a Claude or ChatGPT subscription), your microphone, and optional local models.
3. Log out and back in once, so GNOME loads June's window extension, which computer use needs.
4. Run `june doctor` at any time. It lists anything still missing.

### Windows

Windows is a preview: it builds and its tests pass, but the new window and bar have not been tried on a Windows desktop. Installers are on the [releases page](https://github.com/M-DEV-1/june/releases), and each release's notes say how to install it and whether it is signed.

## Privacy

June runs on your computer and keeps its memory there: the database, recordings, screenshots and config, in `%LOCALAPPDATA%\june` on Windows and `~/.local/share/june` on Linux. June has no analytics, no telemetry and no June account; its developers receive nothing.

- **What June observes.** After you finish first-run setup, June notes the app and window you are using and the text on screen, and on Linux with Tesseract installed reads a picture of the window on your machine when an app won't say what's in it. That picture is not kept and not sent anywhere. On Windows, June has no text recognition yet, so she remembers a window that publishes no text only by its title. Common password managers are skipped. Nothing is observed before setup is done, and Pause observation in the tray menu stops it at any time.
- **Meetings** are recorded only when you say so. Transcription and speaker separation run on your machine.
- **The brain you pick.** Your questions, and the parts of your memory needed to answer them, go to the AI service you chose in setup (Claude Code from Anthropic, Codex from OpenAI, Antigravity or Gemini from Google), under your own account and that service's privacy terms. If that brain is out of allowance or signed out, June asks the next of those services you are signed in to on this computer. A task June carries out on your screen that the picked brain can't finish goes on to Claude Code, if you are signed in to it.
- **Coding sessions.** June reads the session files Claude Code and Codex keep on this computer, to show which session waits for you. What you type goes to a session only after you press Send.
- **Hiding private values.** In work June does on her own, emails, phone and account numbers, passwords and keys that she recognises are replaced by stand-ins before the text leaves your computer, and so are names and addresses once you add the optional local model for it. It misses some, mostly names in languages other than English. Your own questions, voice conversations and pictures of the screen are sent as they are.
- **Background work.** Meeting minutes, the morning brief, the evening close and overnight notes go to the brain you picked, and stay with it after you add on-device models.
- **Memory.** Turning what June observes into memory (summaries of what you did, threads, notes and their upkeep) goes to Google's Gemini API whenever a Gemini API key is set, whichever brain you picked. Without a key it runs on your machine once you add the optional on-device text model; with neither, it is not done and June keeps only the raw activity log. The short note of what you are working on right now runs on the on-device model whenever one is added, key or not, and goes to the brain you picked when that model can't answer.
- **When background work can't be answered** (a spent allowance, an expired login), June hands it to another of those services you are signed in to on this computer. Turn that off in setup or in Settings → Brain ("If your chosen AI can't answer, try my other signed-in AIs"), and background work goes only to the brain you picked, and to Gemini for memory when a key is set. The switch covers background work only: it does not stop a question being handed on, or a task going on to Claude Code. Grok (xAI) is only ever used if you choose it yourself.
- **With a Gemini API key**, a voice conversation streams your microphone, and the parts of your memory needed to answer, to Google while it is open. A picture of your screen goes to an AI service only when you ask June something and she has to look.
- **With an Exa or Tavily key**, web searches go to that service.
- **Plan usage.** To show how much of each plan is left, June asks the services you are signed in to (Anthropic, OpenAI, Google for Antigravity, xAI, Tavily) for your account's usage and whether the login still works. Nothing from your memory goes with it. Settings has a switch for the Claude one, which reads an undocumented Anthropic endpoint.
- **Other connections.** Once a day June asks GitHub whether a newer release is out. Untick **Check for updates** in the Windows installer, or turn it off in Settings, and it only checks when you ask. Optional local models download from GitHub and Hugging Face only when you ask for them.

The Windows installer shows a short form of this notice on its only page, before it installs anything. Uninstalling asks whether to delete your June data too.

## Uninstall

**Windows:** Settings → Apps → Installed apps (Apps & features on Windows 10) → June → Uninstall. It asks whether to delete your June data (memory, recordings, downloaded models) as well; the default keeps it. A silent uninstall, `%LOCALAPPDATA%\Programs\June\unins000.exe /VERYSILENT`, keeps the data unless you add `/PURGE`.

**Linux:**

```bash
curl -fsSL https://raw.githubusercontent.com/M-DEV-1/june/main/packaging/uninstall.sh | bash
```

This removes June's files and leaves your data folder.

## Build from source

Needs Go 1.25+, Rust and pnpm.

```bash
git clone https://github.com/M-DEV-1/june.git && cd june
make release
```

On Windows, with Rust's MSVC toolchain and, for the installer, [Inno Setup 7](https://jrsoftware.org/isinfo.php):

```powershell
powershell -ExecutionPolicy Bypass -File packaging\release-windows.ps1
```

It leaves `June-Setup-x64.exe` and `june-windows-x86_64.zip` in `dist\windows`.

## Code signing policy

Free code signing provided by [SignPath.io](https://about.signpath.io), certificate by [SignPath Foundation](https://signpath.org).

- Committers and reviewers: [@M-DEV-1](https://github.com/M-DEV-1)
- Approvers: [@M-DEV-1](https://github.com/M-DEV-1)

Only the release workflow in this repository (`.github/workflows/release.yml`), running on GitHub's own runners, submits files for signing, and every release-signing request is approved by hand. Signed are June's own programs (`june.exe`, `junew.exe`, `june-window.exe`), the installer `June-Setup-x64.exe`, and the Inno Setup program inside it that runs the install and stays behind as the uninstaller `unins000.exe`; the Microsoft Visual C++ runtime files shipped beside them are Microsoft's and keep Microsoft's signature. What June sends and where is described under [Privacy](#privacy).

## License

GPLv3
