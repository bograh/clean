# Roadmap

Junk `clean` doesn't find yet, roughly in the order it's worth doing. Everything `clean` finds today is listed in the [README](README.md).

## Safe to add (your own files, no sudo)

- **Crash dumps and logs:** `%LOCALAPPDATA%\CrashDumps` on Windows, `~/Library/Logs/DiagnosticReports` on macOS, core dumps in `/var/lib/systemd/coredump` on Linux (this one needs sudo), and `~/.npm/_logs`.
- **Trash on other drives (Linux):** the freedesktop.org spec keeps a trash per mounted drive, in `<mount>/.Trash-<uid>` or `<mount>/.Trash/<uid>`. Only the home trash is scanned now.

## Big, but deleting loses data (mark the category `!`)

These would go in categories with `Risky: true`, and each item would need a `Warning` that says what is lost.

- **Local AI models:** `~/.ollama/models`, LM Studio's model folder, and the Hugging Face hub cache (`~/.cache/huggingface/hub`). The Hugging Face cache is currently offered as an ordinary app cache, so it should move to this category. Each model is several GB and slow to download again. Ollama models are better removed with `ollama rm`, so its blob store stays consistent.
- **Xcode Archives and iOS device backups (macOS):** `~/Library/Developer/Xcode/Archives` and `~/Library/Application Support/MobileSync/Backup`.
- **Local Kubernetes and VMs:** minikube (`~/.minikube`, delete with `minikube delete`), kind clusters (`kind delete cluster`), and old Vagrant box versions (`vagrant box prune`).
- **Old installers in `~/Downloads`:** `.iso`, `.dmg`, `.pkg`, `.deb`, `.rpm`, `.msi`, `.exe`, `.AppImage` and large `.zip` files older than some number of days.

## Root or system junk

Linux system junk (journal logs, package caches and disabled snap revisions) is done, run through sudo. The same approach would extend to:

- **Flatpak unused runtimes:** `flatpak uninstall --unused`. It can't preview what it would remove, so `clean` would need to work out the unused runtimes itself: runtimes no installed app or extension uses, for user and system installs. Only system installs need sudo.
- **Old Linux kernels:** risky; on Debian and Ubuntu `apt autoremove` already does this. Probably leave it out.
- **macOS:** Time Machine local snapshots (`tmutil listlocalsnapshots /`, `tmutil deletelocalsnapshots`).
- **Windows:** `C:\Windows.old` and the Windows Update download cache (`C:\Windows\SoftwareDistribution\Download`). These need an elevated (UAC) step, which works differently from sudo.

## Give space back to the host

- **Docker Desktop's VM disk:** the same problem as the WSL disk. Deleting images frees space inside the VM, but the disk file on Windows (`docker_data.vhdx`) or macOS (`Docker.raw`) doesn't shrink. `clean` could show the gap after deleting Docker items and explain how to compact the disk, as it already does for WSL.

## Not planned

- **Large-file and duplicate finders:** they would turn `clean` into a general disk analyser (like ncdu) and lose the guarantee that what it lists is safe to delete.

## Known gaps in what's already there

- **Untested on Windows and macOS:** the Trash and Recycle Bin, Electron and browser caches, and the version managers on those systems are covered by unit tests on Linux only, not run on a real machine.
- **Recycle Bin:** files are deleted directly, so Explorer may show a full Recycle Bin icon until it refreshes.
- **Open apps:** Electron caches are deleted without checking whether the app is running. Closing the app first is only advised in the group description.
- **The sudo path is untested end to end:** the password prompt and the system commands haven't been run on a real machine yet.
- **sudo note in the list:** when sudo gets no password and nothing else is selected, `clean` goes back to the list, which doesn't show why the system items were deselected.
