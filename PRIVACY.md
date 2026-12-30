# Privacy

Lumen accesses the user's selected USB-connected Android device through the Windows Portable Devices API. It copies selected files to the chosen local directory and stores local indexing information, including source paths, file size, timestamps and content hashes. It stores a device pairing, preferences, backup history, and pending approvals in the current Windows user's local application data directory. This is local runtime data, not bundled sample or account information.

The app includes no account system, online backup service, advertising or application telemetry. It does not intentionally send media, device identity, paths or charging/location information over the internet. The embedded interface uses a local WebView2 document with network resources disabled. The WebView2 Runtime itself is a Windows component with its own Microsoft privacy behavior.

Backups and recovery files are ordinary files, not encrypted by Lumen. Protect the destination drive and Windows account appropriately. Explicitly approved phone deletions may be permanent. Review the paths and use disposable files to test first.
