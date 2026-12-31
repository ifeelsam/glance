<p align="center"><img src="static/logo.svg" alt="" width="96"></p>
<h1 align="center">homelab-screen</h1>

![Every app on one page, and what is broken. Demo data.](docs/screenshot.jpg)

<p align="center"><img src="docs/phone.jpg" alt="Home and the control center on a phone. Demo data." width="760"></p>

![The control center. Demo data.](docs/control-center.jpg)

![The listening room over a photo background, with frosted glass tiles and colours that follow the picture.](docs/listening-room.jpg)

![The request desk. Demo data.](docs/requests.jpg)

A home screen for self-hosted apps. Links switch between local and public
URLs per visitor, broken apps stand out, and you can restart them from the page.

**New to it, or something looks wrong?** Read [SETUP.md](SETUP.md): the setup
checklist, pairing, the Docker proxies, widget keys, and a troubleshooting table.

## Install

Works on any Linux server with systemd (Debian, Ubuntu, Fedora, Arch, Raspberry
Pi OS and so on), on x86_64 and arm64. You need `curl`, `tar` and `sudo`.

    curl -fsSL https://github.com/ifeelsam/glance/releases/latest/download/install.sh | sudo sh

It downloads the release for your CPU, checks its checksum, installs the program
and a systemd service, writes a starter config and starts it. Then open
`http://<server-ip>:7070` from another device on your network.

The installer does not open ports, create accounts besides a `homelab-screen`
system user with no login, or send anything anywhere. Read it first if you like:
`curl -fsSL https://github.com/ifeelsam/glance/releases/latest/download/install.sh | less`.

### Set it up

Edit the config and list your services. Changes show on page refresh.

    sudo nano /etc/homelab-screen/config.json

Set your LAN address, ports and public hostnames (see `config.example.json` in
`/usr/local/share/homelab-screen` for every option). An empty `public` means
local only, an empty `local` always uses the public URL. Other settings need a
restart: `sudo systemctl restart homelab-screen`.

Check on it with `systemctl status homelab-screen` and `journalctl -u homelab-screen -f`.
The things that most often trip people up are in [SETUP.md](SETUP.md).

### Upgrade

Run the install command again. Your config and history stay. To pick a version:

    curl -fsSL https://github.com/ifeelsam/glance/releases/latest/download/install.sh | sudo sh -s -- --version v1.0.0

### Uninstall

    curl -fsSL https://github.com/ifeelsam/glance/releases/latest/download/install.sh | sudo sh -s -- uninstall

This stops and removes the service and program but keeps your config and uptime
history, in case you come back. To erase those too, add `--purge`. It also works
without the internet: `sudo sh /usr/local/share/homelab-screen/install.sh uninstall --purge`.

If you started the Docker proxies below, remove them with
`docker compose -f docker-proxy.yml down`.

### Manual install

If you would rather not run a script, or have no systemd: download
`homelab-screen_linux_<amd64|arm64>.tar.gz` and `checksums.txt` from the
[releases page](https://github.com/ifeelsam/glance/releases), check with
`sha256sum -c --ignore-missing checksums.txt`, unpack, and run
`./homelab-screen -config config.json`. The tarball holds a ready systemd unit
(`homelab-screen.service`) to adapt. To build from source you need Go 1.25:
`go build -o homelab-screen .`, or `go run . -config config.json` to try it
(the server widget reads `/proc`, so it needs Linux).

## The page

- **The sentence** at the top says what is broken, what is starting again, and
  when the server itself cannot be reached. Healthy apps show no status.
- **Tiles** follow the order of your config. Audiobookshelf, Immich, Jellyfin and
  Jellyseerr get a bigger tile with live numbers once you give them a key.
- **Home and Away** are picked for you. Click the other one to override it, and
  click back to return to automatic. An open page checks again when you return to
  it, so a phone that left the house does not keep the local links.
- **Find:** press `/` or `Ctrl/⌘ K`, type a few letters ("jf" finds Jellyfin) and
  press Enter. Typing a group name finds the whole group.
- **Details:** the dots on a tile, or hold a tile on a phone (with a small buzz where the
  phone has one; a line says so the first time). On a phone the panel is a bottom sheet:
  pull it down to close. Hover effects only happen where there is a mouse, so a tap
  never leaves one stuck behind. On narrow tiles the Server tile shows icons and numbers
  for what is running and what has an update. Uptime, outages,
  both links, and the container's controls and logs. A tile that is down opens
  this panel when you tap it, since its page would not load; Ctrl/⌘-click still
  follows the link. Start, stop and restart need a paired device, which you can
  set up from the panel itself.
- **Server** shows how many containers run, updates waiting, and CPU, memory, disk
  and the hottest temperature. It opens the control center, where you can also hide
  the stats.
- **Background:** the picture button next to Home and Away. What you pick shows on
  every page, not just this one. Pick a solid colour, a
  gradient, pictures you upload, or your Immich photos, then dim or blur it so the
  text stays readable. The choice is kept per browser. Uploaded pictures stay in
  that browser and are never sent to the server; big ones are shrunk first, and with
  several one shows each day. Immich photos are fetched by the server and need
  `"background": true` on the Immich widget (below). An Unsplash photo needs a free
  key in `widgets.unsplash.key`; see [SETUP.md](SETUP.md#unsplash-backgrounds).
- **Colours:** the page's colours are made from one hue. With **Match**, which is the
  default, they follow the background you pick: a warm photo gives warm greys, a blue
  one cool. Or choose a palette (Teal is the original look, plus Ocean, Violet, Rose,
  Amber, Forest, Graphite) or any colour of your own. **Light or dark** can follow the
  system or be forced. **Frosted glass** makes tiles and panels see-through and blurred
  over a picture. Text keeps at least a 7 to 1 contrast whatever you choose, and
  the choice shows on every page.
- **Version and updates:** the foot of the page says which version you are running.
  With `"updateCheck": true` in the config it also says when a newer release exists,
  by asking GitHub once every twelve hours (nothing about your setup is sent). It is off
  by default, and it never installs anything: upgrading is the same one-line install.
- **First run:** until you add an app of your own, the page shows a short welcome with
  the three things to do.
- Light or dark follows your system.
- **Motion** only happens when something does: an app that dies turns red from
  its logo, a restart runs a ring round its tile, and opening an app grows its
  tile to fill the screen. Nothing loops on an idle page, and Reduce Motion turns
  it all off.
- **Logos** for about a hundred self-hosted apps are bundled, from
  [dashboard-icons](https://github.com/homarr-labs/dashboard-icons) (Apache 2.0).
- Logos match the service name. Override with `"icon"`: a bundled name from
  `static/icons`, or an image URL. Unknown apps get their initial. To bundle a
  new logo, drop an SVG or PNG in `static/icons` and rebuild.
- Add it to your phone's home screen for an app icon.
- The logo is generated by `python3 brand/mark.py` (needs `rsvg-convert`).

## Live tiles and stats

`url` is as seen from the server.

| What | Shows | Needs |
|---|---|---|
| Audiobookshelf | Current book and time left. Opens the listening room | `url` and `key`. Progress and history are that user's |
| Immich | Photos, videos, storage | API key of an admin, with `server.statistics` |
| Immich, `"photos": true` | A photo from this day in a past year | The key also needs `memory.read` and `asset.view` |
| Immich, `"background": true` | Your favourites, or an album, as the page background | The key also needs `asset.read`, `album.read` and `asset.view` |
| Jellyfin | How many are playing, library counts | Dashboard, API Keys |
| Jellyfin, `"titles": true` | What is playing, its artwork and how far along | Nothing more |
| Unsplash background | One photo a day from a topic you choose, with the photographer credited | A free Access Key from unsplash.com/developers, as `widgets.unsplash.key` |
| Jellyseerr (or Overseerr, Seerr) | Requests waiting, on the way, and in the library. Opens the request desk | An admin's API key: Settings, General |
| Jellyseerr, `"titles": true` | Titles, posters and who asked, on the tile and the desk | Nothing more |
| Server | CPU, memory, disks, network, a temperature ring per chip | Nothing. Linux only. Add mounts to `disks` |
| Memory per container | RAM of every running container | `docker.read` and the read proxy below |

`photos`, `background` and `titles` are off by default, because anyone who can open the page sees
them. For Jellyseerr that includes the names of the people who ask. Photos are the key owner's own Immich memories: only timeline pictures, never
archived or locked ones, and the page can fetch no others. On days without any, the
tile shows the counts.

### The request desk

The Jellyseerr tile shows what waits for a decision, or what is on the way, or the
total, and opens `/requests`: the request that needs you first (with the others
stacked behind it), the counts, a wall of posters you can filter, requests per
week for twelve weeks, who asks the most, and what is trending, marked with what
you already have. It is read only: to approve or decline, use the buttons on the
lead, which open Jellyseerr's own list. Without `"titles": true` you get the numbers
and the weekly chart, nothing that names a title or a person.

Posters come from TMDB's public image host. Your server fetches them, so your
browser never contacts TMDB, and only pictures the page was just told about can be
fetched. The key needs to be an admin's so the list of people can be read.

Up/down checks run from the server against each service's local URL (public if
there is none), cached for 20 seconds. Any answer below HTTP 500 counts as up.
Self-signed certificates are accepted for private IP addresses only.

An app with both links has its public one checked too, so a dead tunnel does not
hide behind a working local address. This starts counting once the link has
answered the server at least once, because some routers cannot reach their own
public address from inside.

Anyone who can open the dashboard sees widget data, book covers, outage history,
container names and ports. Keys never reach the browser.

## Files

List folders in the config and a **Files** tile opens a browser for them. It is read only unless you say otherwise:

    "files": ["/srv/media", "/srv/backups"]

Browse, filter, sort, switch between a list and a grid with thumbnails, and open
a file to preview it: pictures, video and audio (with seeking), PDFs and text.
Anything else downloads. Arrow keys move between files, and Back goes up a folder.
Each folder is named by its last part, such as "media".

- **Read only by default.** To allow changes in a folder, also list it under
  `"filesWritable"`. There you can upload (the button, or drop files on the page),
  make folders, rename, and delete. Delete moves things to a `.glance-trash` folder
  at the top of that folder, and deleting from the trash is final. Changes need
  a device that may restart containers (a passkey check, if you set one up).
  Nothing is overwritten. The service also needs write access: see
  [SETUP.md](SETUP.md#changing-files).
- **Only those folders.** A path with `..`, or a symlink that leads out of a folder,
  is refused, even if it changes while a request is running. Dot files are hidden
  until you tick "Hidden files".
- **A paired device is needed**, as for container logs, because file names and
  contents can be private. Away from home the usual away rules apply.
- **HTML and scripts never run.** HTML is shown as text, other types download, and
  everything is sent with `nosniff` and a sandbox header.
- **The service must be allowed to read the folders.** It runs as the
  `homelab-screen` user and cannot see `/home` by default. See
  [SETUP.md](SETUP.md#files).

## Listening room

The Audiobookshelf tile opens the listening room: the current book, your shelf, a
listening calendar, your weekly rhythm and the year so far.

Add `"player": true` to the Audiobookshelf widget and it plays books itself: press
Resume or click a book on the shelf. A dock at the bottom has
play and pause, 30 second skips, chapters, speed, a sleep timer (15, 30 or 60
minutes, or the end of the chapter) and lock-screen controls. Audio streams
through this server, so the key stays private.

Progress is saved to Audiobookshelf every 15 seconds and on pause, as its own
"Homelab Screen" device, so you can carry on in the Audiobookshelf app. Know that:

- Playing writes to the key's listening history. That is why it is off by default.
- Anyone who can open the dashboard can start books and change that progress.
  Keep the public address behind a login, such as Cloudflare Access.
- It plays files directly. A book the browser cannot decode (some codecs, or one
  needing conversion) says so and offers the Audiobookshelf page instead.
- Playback stops when you leave the listening room.
- Streaming over the internet uses your upload bandwidth.

## Watching and alerts

The server checks every service every 30 seconds (`-interval`), whether or not
the page is open. A service counts as down after two failed checks in a row.
History survives restarts in the `-state` file.

For phone alerts set `notify` to an [ntfy](https://ntfy.sh) topic URL, a Discord
webhook, or any URL that accepts a text POST:

    "notify": "https://ntfy.sh/pick-a-long-random-name"

Then send a test:

    sudo homelab-screen -config /etc/homelab-screen/config.json -test-notify

You are told when a service or its public link goes down or comes back, when a disk passes 90% full
and when a sensor passes 85°C. Anyone who knows a public ntfy topic can read it.
The dashboard runs on the server it watches, so it cannot report that server
being off or offline.

## Setup check

A note appears under the apps when a local URL uses a port its container does not
publish, or a container with an open port is missing from the page. Containers on
the host network publish no ports and are not checked. Some containers are
helpers that are not apps, such as the `nextcloud-aio-*` ones that Nextcloud AIO
starts. A note about one has a "Don't show this again" button. The server
remembers the choice in its state file, so it holds on every device, and "Show
hidden" lists them so you can undo it. Hidden containers still show in the control
center. Only the home network can press the button. More in
[SETUP.md](SETUP.md#setup-notes-under-the-tiles).

## Control center

The Server tile opens the control center. It is built to fit a whole server on one
screen: ten minutes of CPU (point at it to read any moment), what is using the memory,
disk, network and a ring for each temperature sensor (full at the limit the chip
reports, with the word warm or hot when it nears it). Below are all containers, grouped
by compose project, in as many columns as fit.

- Each row has a switch that starts or stops the container (stopping asks "Stop?"
  first), its CPU and its memory. Point at a row for Restart and Logs.
- Press a row for its card: live CPU and memory, the end of its log, the image,
  published ports and a link to the app. The arrow keys walk from one to the next.
- A row says more only when something is unusual, such as "Unhealthy" or "Up 2m", and
  shows a small graph only while it is busy.
- Ctrl K, or ⌘K, or `/` finds or runs anything: "restart jellyfin", "logs sonarr",
  "stop everything in immich".
- Switch off or restart a whole stack from its heading, or press the heading to fold it.
- Sorted by CPU or memory, the list holds still while you point at it.
- **Recent** lists what was done here and which apps went down or came back.

At home anyone can see the list; changing anything needs
a paired device (below). Pairing has a few traps, such as being refused over plain
HTTP; see [SETUP.md](SETUP.md#controlling-containers-pairing).

Start the socket proxies on the server:

    docker compose -f docker-proxy.yml up -d

Then set, in the config:

- `docker.read`: listing, stats, logs and update checks.
- `docker.control`: start, stop, restart.
- `docker.update`, the third proxy (`http://127.0.0.1:2377`): updates. Optional. While
  it is empty the Update buttons still show, and pressing one lists the steps.
- `docker.away`: `"off"` (default) or `"passkey"`. See below.
- `docker.allowHTTP`: let devices pair over plain HTTP. Off by default.

Unpaired browsers at home see the list when they open Glance by IP address,
`localhost`, or a name you list in `"hosts": ["myserver"]`.

**Updates.** Glance asks Docker whether each image's registry has something
newer, at most once a day and when you press the arrow beside Up to date. Docker Hub limits
anonymous lookups, so it does not check more often. Updating pulls the new image,
then replaces the container with one made the same way: same name, volumes
(anonymous ones too), ports, networks, environment and labels. Settings that
came from the old image are dropped, so the new image's own apply. If the new
container fails to start, or stops within five seconds, the old one is put back.
The old image stays on disk until you prune it.

Glance will not update:

- its own Docker proxies,
- a container whose network another one uses (`network_mode: container:`), such
  as a VPN with a torrent client behind it: update those from a terminal,
- images built locally or pinned to a digest.

A container replaced this way works with `docker compose` as before, but compose
may recreate it once more the next time you run `up`.

Know the limits:

- The update proxy can create containers, which is as good as root on the
  server. Leave it out if that is not worth it to you.
- Logs can contain secrets, so they need a paired device too.
- The proxies listen on loopback without auth. Any process on the server,
  including host-network containers, can use them as they allow.
- Stopping one container of a multi-container app (Immich) stops only that one.
  Leave Nextcloud AIO to its own admin panel.

## Paired devices and passkeys

There is no password. Each browser that may control containers is paired once,
and stays paired until you remove it.

![Devices](docs/devices.jpg)

**Pairing.** Press **Pair this device** in the control center and give it a
name. Glance writes a 6-digit code to its own log:

    journalctl -u homelab-screen -n 5
    PAIRING: "Sam’s PC" (192.168.1.20, at home) asks to pair. Code: 482 913, good for 5 minutes.

Type it in, and the browser is paired. Only someone who can read the server's
log sees the code, which is the point. A device that is already paired can
approve instead, under **Devices**: check that both screens show the same four
letters before you press Approve.

The browser then holds a random 256-bit token in a cookie that page scripts
cannot read, that other sites cannot send (`SameSite=Strict`), and that over
HTTPS is bound to this host (`__Host-`). Glance stores only its SHA-256 hash,
in `devices.json` next to the uptime history (mode 600; `-devices` to move it).
Removing a device under **Devices** stops its cookie at once. **Forget** on the
current device signs it out.

**Passkeys.** Add one right after pairing (the button is offered then). From
then on these ask for your fingerprint, face or PIN, at most once every 10
minutes per device:

- updates, and Update all,
- approving or removing other devices, and removing passkeys,
- any action away from home.

Starting, stopping, restarting and logs at home need only the paired device.
The first passkey can be added only in the 15 minutes after a device was
paired, and later ones only after confirming with an existing one, so a stolen
cookie cannot add its own. To add the first one later, pair the device again.
A passkey is made for one hostname: one added at `glance.example.com` works
there only. Glance checks the origin, that you were verified, the signature
(ES256, Ed25519 or RS256) and the signature counter, which catches some cloned
keys.

**Away from home.** A paired device can always see the containers. To also
act, set `"away": "passkey"`: every action away from home then needs a passkey
check. With `"off"` it can only look. "Home" is the same detection that picks
local links: the LAN directly, or the tunnel from your home's public address.

**HTTPS.** Pairing is refused over plain HTTP, because anyone on the same Wi-Fi
could copy the token as it goes by. Use the HTTPS address (Cloudflare, or Caddy
on the LAN), or open `http://localhost` on the server itself. Passkeys work only
over HTTPS or on `localhost`, and never at an IP address. If you accept the risk
on a network only you use, `"allowHTTP": true` permits pairing over HTTP.

What this does not protect against:

- Malware on a paired device can steal the cookie. Passkeys keep it from
  updating anything or acting away from home, but at home it could start and
  stop containers until you remove the device.
- Anyone who can read the server's log can pair. They could already do more.
- The update proxy is root-equivalent. Leave it off if you do not need it.

Pairing is rate limited: a request lasts 5 minutes and allows 5 wrong codes;
10 wrong codes across requests pause pairing for 15 minutes. Every pairing,
approval, removal and passkey change is in the server log and the **Recent**
list. `docker.password` from older versions is ignored, with a note in the log.

## Cloudflare Tunnel

- Point the public hostname at `http://localhost:7070`. The visitor IP header is
  trusted only from loopback, so a LAN IP here makes detection always say public.
  This assumes `cloudflared` runs on the host or with host networking.
- Put Cloudflare Access on that hostname. Links and widgets have no login of
  their own.
- Do not port-forward 7070. If the server has public IPv6, firewall the port.

## How detection works

- Direct visit from a private address: local.
- Through the tunnel: local if the visitor's IP is your home IPv4, or in your
  home IPv6 /64. The server learns these from `cloudflare.com/cdn-cgi/trace`
  every 5 minutes.
- Wrong guess (VPN and such): use the Home / Away switch.

## License

MIT, see `LICENSE`. Bundled logos and fonts keep their own licenses (see Credits).

## Credits

Service logos come from [Dashboard Icons](https://github.com/homarr-labs/dashboard-icons)
(Apache-2.0, `static/icons/LICENSE.txt`) and remain their owners' trademarks.
Familjen Grotesk is under the SIL Open Font License (`static/fonts`).
