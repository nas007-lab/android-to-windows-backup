# Android to Windows Backup

Transfer and back up Android photos, videos and documents to a Windows PC over a USB cable. Lumen uses local MTP file transfer, incremental backups, content verification and a searchable media library; no companion Android app or cloud account.

**[↓ Download v1.2](https://github.com/nas007-lab/android-to-windows-backup/releases/download/v1.2/Lumen-1.2-Windows11-x64.zip)** · [Release notes](https://github.com/nas007-lab/android-to-windows-backup/releases/tag/v1.2) · [SHA-256 checksums](https://github.com/nas007-lab/android-to-windows-backup/releases/download/v1.2/SHA256SUMS.txt)

Windows 11 x64 · portable ZIP · WebView2

[![Android to Windows Backup dashboard and demo media library](screenshots/share-card.png)](https://github.com/nas007-lab/android-to-windows-backup/releases/tag/v1.2)

Lumen is a local Windows desktop app for backing up photos, videos and documents from USB-connected Android phones. It uses Windows Portable Devices (MTP) to copy files directly to a selected local or external drive, verify their contents and organize them by year and source folder. No Android app, cloud account or online storage is required.

## Quick start

1. Download and extract the entire ZIP. Open Lumen.exe.
2. Unlock your Android phone, connect a USB data cable and select File transfer.
3. Choose a destination and Back up all; then use Update backup for later changes. Verify copies before deleting originals.

## Screenshots

Actual application-interface captures with a generic Android handset, mock USB device and synthetic example media. No personal files or device details.

**USB backup dashboard**

![Lumen USB backup dashboard with an unbranded Android phone](screenshots/usb-backup.png)

**Media library and multiple selection**

![Lumen media gallery with six fictional files and two selected](screenshots/media-library.png)

## Download

Download the Windows x64 ZIP from [Releases](../../releases), extract the whole folder and open `Lumen.exe`. Windows 11 x64 and the Microsoft Edge WebView2 Runtime are required. The executable is unsigned; verify the release checksum and download only from this repository. An existing Lumen installation can open its existing backup folder and settings; a new installation has no preconfigured device, account or backup history.

1. Unlock an Android phone, connect it via a USB data cable, and select **File transfer**.
2. Select the device (if multiple devices are connected), file types and destination.
3. Choose **Back up all**, or **Update backup** for later changes.

## Features
- Full and incremental backups; content deduplication and SHA-256 verification.
- USB reconnect updates while Lumen is running, after a successful manual pairing.
- Browse, sort, search and filter the local backup with thumbnail or list views.
- Multi-select files and review individual linked originals before approved deletion.
- Offline approved deletion queue, recovery copies, cancellation and safe verification against linked source paths and original content.

**Important:** USB phone deletion can be permanent. Lumen only acts on checked, explicitly approved phone paths. It checks matching device identity, path, size, available timestamp and SHA-256 content. Uncertain results are not blindly retried. Restoring a PC recovery copy cannot undo a completed phone deletion. Test deletion on a disposable file before using it on valuable media. Physical USB deletion and Windows shell integration have not been independently tested on real hardware.

The app can see only USB-shared storage exposed by the phone, not protected app-private folders. It is not a full Android backup or restore utility. Keep original files until you have verified your backup.

## Privacy and building

Lumen's interface and media operations run locally. It does not contain preloaded personal information, phone identifiers, accounts, files, location or private links; no cloud dependency, login or telemetry is part of the application. See [Privacy](PRIVACY.md). The Microsoft WebView2 Runtime is a system dependency governed by Microsoft's own policies.

Read [START-HERE.txt](START-HERE.txt) for detailed operating instructions and [BUILD.md](BUILD.md) for Go build/test instructions. The original source is available for inspection; bundled third-party components retain the licenses in [Notices.txt](Notices.txt).

## AI-assisted development

Developed under human direction with AI assistance from OpenAI ChatGPT and Codex. Project design, decisions and release approval remain human-led.

## Frequently asked questions

**Do I need Wi-Fi, a cloud account or an Android app?** No: the app uses the phone’s ordinary USB file-transfer mode.

**Is this a complete Android system backup?** No. It backs up storage exposed over MTP, not private app data or OS state.

**Can it delete photos on my phone?** Only after explicit review and approval of linked originals. USB deletion can be permanent; test on disposable files first.

## Feedback and related apps

If the app is useful, consider starring it on GitHub so other people can find it. [Report a reproducible bug or suggest an improvement](https://github.com/nas007-lab/android-to-windows-backup/issues/new/choose). Please omit private links, account names, serial numbers and personal files from reports.

Other projects: [Watt](https://github.com/nas007-lab/watt) · [Chess Game Review](https://github.com/nas007-lab/chess-game-review).
