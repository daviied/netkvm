# NetKVM

Share one USB keyboard, mouse and other USB devices between computers over Ethernet — no KVM switch.

A small Ubuntu Server VM on Proxmox owns the physical USB devices. Computers on the LAN run the NetKVM client.

- **Keyboard and mouse** use a dedicated low-latency input protocol (TLS over TCP with `TCP_NODELAY`, ~4–7 byte messages). Not USB/IP.
- **Other USB devices** (drives, webcams, game pads, audio, ...) use **USB/IP**.
- **Switch** all devices with a hotkey, or take single devices from the client's control panel.
- **Web UI** on the host to set hotkeys, device modes and assignments.

```
 USB keyboard/mouse/devices
          │  (Proxmox USB passthrough)
 ┌────────▼─────────┐  input protocol :24850 (TLS)   ┌─────────────────┐
 │ Ubuntu VM        │───────────────────────────────▶│ Windows / macOS │
 │ netkvm-host      │  USB/IP :3240                  │ / Linux client  │
 │ web UI :8080     │───────────────────────────────▶│ (tray app)      │
 └──────────────────┘                                └─────────────────┘
```

## Downloads

Get installers from [Releases](https://github.com/daviied/netkvm/releases):

| Package | For |
|---|---|
| `netkvm-host_<ver>_amd64.deb` | Ubuntu/Debian host VM |
| `NetKVM-Client-<ver>-windows-x64-setup.exe` | Windows 10/11 client |
| `NetKVM-Client-<ver>-macos.pkg` | macOS 11+ client (Intel + Apple Silicon) |
| `netkvm-client_<ver>_amd64.deb` | Ubuntu/Debian desktop client |

## 1. Host setup (Proxmox + Ubuntu Server VM)

1. Create an Ubuntu Server 24.04 VM (1 vCPU, 1 GB RAM is plenty). Give it a static IP or DHCP reservation.
2. In Proxmox: **VM → Hardware → Add → USB Device**, pick the keyboard, mouse and each other device (by *Vendor/Device ID* so it follows the device; or by *Port* to pass a whole port). For many devices, pass through a whole USB controller with **PCI Device** instead.
3. In the VM:
   ```bash
   sudo apt install linux-modules-extra-$(uname -r)   # provides usbip-host (skip if already present)
   sudo apt install ./netkvm-host_<ver>_amd64.deb
   ```
4. Open `http://<vm-ip>:8080`. Default password: **`password`**. Change it in **Security**.
5. If the VM has a firewall, allow TCP **24850** (clients), **3240** (USB/IP), **8080** (web UI).

The host runs as the systemd service `netkvm-host` (`journalctl -u netkvm-host -f` for logs). Config is in `/var/lib/netkvm/config.json`. To set a different first-run password, add `Environment=NETKVM_PASSWORD=...` to the service before the first start.

## 2. Client setup

Install the client, then open its control panel (tray icon → **Open control panel**). Enter the host IP, the password and a name for this computer. On first connect the client pins the host's TLS fingerprint; compare it with the one in the host web UI.

### Windows
- Run the setup. It registers a logon task that starts the client **elevated without a UAC prompt** (needed to type into admin windows and to attach USB/IP devices). Start it from the Start menu entry *NetKVM Client*.
- For non-keyboard/mouse USB devices install **[usbip-win2](https://github.com/vadimgrn/usbip-win2/releases)**. The client finds `C:\Program Files\USBip\usbip.exe` automatically.

### macOS
- The package is not notarized: right-click the `.pkg` → **Open**, or allow it in **System Settings → Privacy & Security**.
- Grant **Accessibility** to NetKVM when asked (System Settings → Privacy & Security → Accessibility), then quit and reopen it from the tray. After each update you may need to toggle it off and on again.
- macOS has no USB/IP driver, so only keyboard and mouse are forwarded to a Mac.
- PC keyboard on a Mac: tick **Swap Alt and Win/Cmd keys** if you want the key next to the space bar to be Command.

### Linux (deb)
- `sudo apt install ./netkvm-client_<ver>_amd64.deb`, then log out and in once (udev gives your session access to `/dev/uinput`).
- USB/IP needs the `vhci-hcd` module (`linux-modules-extra` on Ubuntu). The package installs a sudoers rule so the client can attach devices.
- Works on X11 and Wayland (uses the kernel `uinput` device).

## 3. Switching

- **Hotkeys** (set in the host web UI → *Hotkeys*). Defaults: `Ctrl+Alt+→` next computer, `Ctrl+Alt+←` previous computer. Add combos like `Ctrl+Alt+1` → *Switch to laptop*. A hotkey moves every device whose **Hotkey switch** box is ticked.
- **Client control panel**: *Take* / *Release* single devices, or *Take all*.
- **Tray menu**: *Take all devices*, *Release my devices*.
- **Host web UI**: pick the computer per device, or *Switch all to…*.

Hotkeys are detected on the host, so they work no matter which computer has the keyboard. The final key of a combo is never sent to any computer, and held keys are released on the old computer when you switch.

## Device modes (host web UI)

| Mode | Meaning |
|---|---|
| auto | Keyboards and mice → `input`; everything else → `usb` |
| input | Host grabs the device and forwards key/mouse events (lowest latency) |
| usb | Exported with USB/IP; the owning client attaches it |
| ignore | Left alone |

Tip: set a keyboard to `usb` if you need it at a Windows login/UAC screen (see limits).

**Power cycle** (Devices table): turns the device's USB port off for 2 s and on again, like unplugging it. Real power is cut only on hubs with per-port power switching (most cheap hubs switch all ports together, so the device only disconnects and reconnects). If the port cannot be switched, the host sends a USB reset instead.

USB devices stay on their normal host driver until a client imports them. Some devices (for example the HP Prime calculator) reset when nobody polls them, so they are bound to USB/IP only at import time and returned when the client lets go.

## STM32 debugging over IP (GDB mode)

Set an ST-Link's mode to **gdb** in the host web UI (Devices). The host then runs OpenOCD next to the probe (the host package recommends `openocd` and `stlink-tools`; install them with `sudo apt install openocd stlink-tools` if they are missing). The chip is detected automatically; pick the family by hand if detection fails.

- **GDB server**: `host:3333` (next ST-Link: 3334, …). Only the computer selected for the device (by its IP) can connect.
- **Serial port** (ST-Link virtual COM port): raw TCP on `host:5000` (next: 5001, …). Open it with PuTTY (*Raw*, or *Telnet* with negotiation off) or a TCP-to-COM tool. Set the baud rate in the web UI.

**STM32CubeIDE**: *Run → Debug Configurations → STM32 C/C++ Application → your project → Debugger* tab:
1. *Debug probe*: **ST-LINK (OpenOCD)**.
2. Tick **Connect to remote GDB server**. *Host name*: the host IP. *Port number*: `3333`.
3. Debug as usual (flashing, breakpoints and reset work through OpenOCD).

## Wi-Fi mode

Clients on Wi-Fi get mouse movement over UDP (encrypted with AES-256-GCM; the key comes over the TLS link). Each packet carries running totals, so a lost packet never loses movement, and the host sends each update a few times. Clicks and keys stay on TCP. The client also pings the host often to keep the Wi-Fi radio awake.

Client control panel → *Network*: **Auto** (Wi-Fi mode when the route to the host uses a wireless adapter), **Wi-Fi**, or **Ethernet**.

## Updates

The host and clients check GitHub releases every 6 hours (each release has a `SHA256SUMS` file; downloads that do not match are refused).

- Host and Windows client: install automatically (turn off in the web UI / control panel).
- macOS and Linux clients: show *Install update* in the tray and control panel; installing asks for your password.

## Logitech devices

The host web UI → *Logitech devices* changes settings on HID++ mice and keyboards (MX Master, MX Mechanical, etc.) through their Unifying/Bolt receiver, like Logi Options:

- Battery, firmware, DPI, SmartShift (auto / ratchet / free spin + sensitivity), scroll and thumb-wheel direction
- Keyboard backlight (off / automatic / manual level) and Fn-key mode
- Button remap and gestures (hold the gesture button and move up/down/left/right, or press it). Actions: mouse buttons, key combos, or switch computer. The host runs them, so they work on every computer.

Settings are saved on the host and re-applied each time a device wakes or reconnects. The receiver must be in `input` mode. Keyboards without HID++ (for example the original Keychron K6) have no settings here.

## Sleep and wake

Clients tell the host when their computer goes to sleep or turns its screen off (Windows, macOS; Linux via logind and GNOME/KDE screen events). The host then turns off the backlight of HID++ keyboards that the computer owns, and turns it back on at wake. A computer that is disconnected for more than 15 s counts as asleep. The host can also turn backlights off after a set time with no keyboard or mouse input (web UI → *Keyboard backlight*); the next touch turns them back on. This applies to all keyboards: Logitech keyboards over HID++, other USB keyboards (e.g. Keychron) by USB selective suspend, as a sleeping PC does.

**Wake-on-LAN** (host web UI → *Computers*, per computer): a key press or click on a device owned by a sleeping computer sends a magic packet to it. Turn on WoL in the computer's network adapter and BIOS. It works on the same LAN (routers usually block it between subnets).

## VPN / remote clients

USB/IP and the control link work over VPNs. The host limits TCP segments to 1300 bytes (`tcp_mss` in `/var/lib/netkvm/config.json`) so large packets are not dropped on links with a small MTU. If a VPN still stalls, enable MSS clamping on the VPN router.

## Security

- Client ↔ host traffic is TLS 1.3. Clients authenticate with the host password and pin the host certificate (trust on first use).
- USB/IP itself is not encrypted. The host only lets the computer that owns a device (by IP) list or import it. Keep port 3240 on a trusted LAN.
- The web UI uses a session cookie. If you expose it, put it behind an HTTPS reverse proxy (e.g. nginx); the page is a PWA and can be installed from the browser there.
- The client stores the host password in its config file (`%AppData%\netkvm\client.json`, `~/Library/Application Support/netkvm/client.json`, `~/.config/netkvm/client.json`), readable only by your user.

## Limits

- **Windows secure desktop** (login screen, Ctrl+Alt+Del, UAC prompts) does not accept injected input. Use the physical keyboard there, or set the keyboard to `usb` mode for that PC.
- macOS: no USB/IP; mouse acceleration is not applied (use *Mouse speed multiplier*).
- Mouse movement is relative; there is no edge-of-screen switching.

## Build from source

Requires Go 1.26+.

```bash
go test ./...
GOOS=linux  go build -o netkvm-host   ./cmd/netkvm-host
GOOS=windows go build -ldflags -H=windowsgui -o netkvm-client.exe ./cmd/netkvm-client
CGO_ENABLED=1 go build -o netkvm-client ./cmd/netkvm-client   # on macOS
```

CI (`.github/workflows/build.yml`) builds every package on each push. Push a tag like `v0.1.0` to publish a release.

## Ports

| Port | Use |
|---|---|
| 24850/tcp | client connections (TLS) |
| 3240/tcp | USB/IP |
| 8080/tcp | host web UI |
| 127.0.0.1:24851 | client control panel (local only) |
