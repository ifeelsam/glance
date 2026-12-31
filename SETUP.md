# Setup guide and gotchas

Everything that tends to trip people up when setting up Glance (the
`homelab-screen` program), in one place. The [README](README.md) says what it
does and how to install it; this says what to expect on a real server and what to
do when something looks wrong.

Contents: [Checklist](#checklist) · [Files and places](#files-and-places) ·
[Config rules](#config-rules) · [Docker proxies](#docker-proxies) ·
[Controlling containers](#controlling-containers-pairing) ·
[Updating containers](#updating-containers-from-the-page) ·
[Widgets and keys](#widgets-and-keys) · [Colours](#colours-and-glass) · [Unsplash](#unsplash-backgrounds) · [Files](#files) · [Temperatures](#temperatures) ·
[Setup notes under the tiles](#setup-notes-under-the-tiles) ·
[Tunnel, Home and Away](#tunnel-home-and-away) ·
[Troubleshooting](#troubleshooting) · [Odd processes](#odd-processes-on-the-server)

## Checklist

In order. Each step says what you should see.

1. **Install.** `curl -fsSL https://github.com/ifeelsam/glance/releases/latest/download/install.sh | sudo sh`.
   It ends with `Installed vX.Y.Z` (or `Upgraded vA to vB`). Open
   `http://<server-ip>:7070`.
2. **List your apps** in `/etc/homelab-screen/config.json` under `services`. Reload
   the page; no restart needed.
3. **Start the Docker proxies** (only if you want container lists, memory per
   container, the setup check, or start and stop):
   `docker compose -f /usr/local/share/homelab-screen/docker-proxy.yml up -d`.
4. **Set `docker.read` and `docker.control`** in the config, then
   `sudo systemctl restart homelab-screen`. The Server tile now says "N running".
5. **Pair your browser** if you want to start, stop or restart containers
   ([Controlling containers](#controlling-containers-pairing)).
6. **Add widget keys** for the apps you want live tiles for
   ([Widgets and keys](#widgets-and-keys)).
7. **Optional:** `docker.update` for updating containers, `notify` for phone alerts.

## Colours and glass

In the Background sheet, under **Colours**:

- **Match** (the default) makes the greys, tiles and text from the hue of your
  background: a picture's average colour, a gradient's first colour, or a solid colour.
  With no background chosen it stays **Teal**, the original look.
- **Palettes and "Yours"** fix the hue instead: Teal, Ocean, Violet, Rose, Amber,
  Forest, Graphite, or any colour you pick.
- **System / Light / Dark** overrides the system setting for this browser.
- **Frosted glass** turns tiles and panels see-through with a blur. It is on whenever a
  background is set, and does nothing over the plain default look.

Things to know:

- **It is per browser,** like the background, and shows on every page, before the page
  is drawn, so there is no flash of the old colours.
- **Readability is kept.** The colours are built so the text meets a 7 to 1 contrast
  (and secondary text 4.5 to 1) for any hue, light or dark. Very bright photos are
  dimmed by the **Dim** slider so text on glass stays clear.
- **Apps that are down stay orange-red and live tiles keep their own colours.** Only the
  page's own greys follow the palette, so a warning is never lost in the theme.
- **Forcing Light or Dark** does not change a few small things that follow the system
  setting directly, such as the white circle behind dark logos.
- **Unsplash photos** use the colour Unsplash gives for the photo, since a picture
  from another site cannot be read by the page.

## Unsplash backgrounds

The Background sheet offers **Unsplash** once you give Glance a key. It is free:

1. Sign in at [unsplash.com/developers](https://unsplash.com/developers) and press
   **New Application**. Accept the terms and give it any name.
2. Copy the **Access Key**. Not the Secret key: that one must stay secret and Glance
   does not need it.
3. Put it in the config and restart:

   ```json
   "widgets": { "unsplash": { "key": "your-access-key" } }
   ```

4. Open the Background sheet (the picture button), choose **Unsplash**, and type a
   topic such as `mountains`, or pick one from the list.

How it behaves:

- **One photo a day per topic.** **Show another** brings a new one, at most one every
  few seconds. A new application is in Unsplash's "demo" mode, which allows 50
  requests an hour, which is plenty for this.
- **The key stays on the server.** The server asks Unsplash for the photo; your browser
  never sees the key.
- **Your browser loads the picture from Unsplash's own address,** because Unsplash's
  rules require it. That means Unsplash can see that your browser asked for it.
  Photos you upload and Immich photos do not do this.
- **The photographer is credited** in the corner, linked, as Unsplash requires, and
  each photo shown is counted with Unsplash as a download, also required. To hide the
  credit on your own server, add `"credit": false` next to the key. Unsplash's API
  guidelines ask for the credit, so this is your choice to make; they can limit or
  revoke a key that does not follow them, which matters most if you share your server.
- **If Unsplash says no later in the day,** today's photo stays rather than showing an
  error.
- **Your choice is per browser,** like the other backgrounds, and it shows on every
  page (control center, files, requests and so on). You change it from the home page.

## Files and places

| What | Where |
|---|---|
| Program | `/usr/local/bin/homelab-screen` |
| Config (holds API keys) | `/etc/homelab-screen/config.json`, readable by root and the `homelab-screen` group only |
| Example with every option, the proxy file, README, this guide, installer | `/usr/local/share/homelab-screen/` |
| Uptime history, hidden setup notes | `/var/lib/homelab-screen/state.json` |
| Paired devices and passkeys | `/var/lib/homelab-screen/devices.json` (next to the state file; flag `-devices` moves it) |
| Service | `homelab-screen.service`, running as the system user `homelab-screen` |
| Logs, including pairing codes | `journalctl -u homelab-screen -f` |
| Version | `homelab-screen -version` |

Upgrading never touches the config, the history or the paired devices.

**Which version am I running?** It is at the foot of the home page and the control
center ("Glance v0.12.1"), and `homelab-screen -version` prints it. To be told when a newer
release exists, add `"updateCheck": true` to the config: the server then asks GitHub once
every twelve hours and the footer says so. It is off by default because it is the one
thing Glance would otherwise do by itself over the internet.

## Config rules

- **Typos are errors.** Unknown keys are refused, so `"pubic"` stops the page from
  loading and the server log names the file. Fix it and reload.
- **Which changes need a restart.** Edits to your services show on a page refresh.
  For anything else (Docker settings, `notify`, `disks`, widget keys), restart to be
  sure: `sudo systemctl restart homelab-screen`. It takes a second.
- **Empty `public`** means local only. **Empty `local`** means always use the public
  link. An app with neither is listed without a link.
- **`docker.password` is gone.** Older configs may still contain it. It is ignored,
  and the log says so once at startup. Delete the line when you like.
- **A `local` port that is wrong** makes an app look down even though it is fine.
  The setup check notices when it can ([below](#setup-notes-under-the-tiles)).
- **Self-signed certificates** are accepted for private IP addresses only.

## Docker proxies

Glance never touches the Docker socket itself. It talks to small
`docker-socket-proxy` containers that expose only what each job needs, on the
server's loopback address only. `docker-proxy.yml` starts all three:

| Config key | Port | Lets Glance | Needed for |
|---|---|---|---|
| `docker.read` | `http://127.0.0.1:2375` | list containers, read stats and logs, ask registries about new images | the container list, memory per container, the setup check, update checks |
| `docker.control` | `http://127.0.0.1:2376` | start and stop containers | start, stop, restart |
| `docker.update` | `http://127.0.0.1:2377` | create, pull and replace containers | updating from the page |

Gotchas:

- **The proxies are not started by the installer.** Until you run the compose
  file, the Memory widget shows an error (a 502 in the browser console) and the
  Server tile says "No stats, see the log". That is not a bug: start the proxies.
- **The compose file is in `/usr/local/share/homelab-screen/`.** It is replaced by
  every upgrade, so a new release can add a proxy. After an upgrade that mentions
  one, run `docker compose -f /usr/local/share/homelab-screen/docker-proxy.yml up -d`
  again.
- **The update proxy is root-level access.** It can create containers, which means
  anyone who can reach it on the server can become root. It listens on loopback
  only. Leave `docker.update` empty if that is not worth it to you.
- **Any process on the server can use the proxies.** That includes containers on the
  host network. They have no password of their own.
- **Removing them:** `docker compose -f docker-proxy.yml down`.

## Controlling containers (pairing)

There is no password. Listing and reading are open to anyone at home; changing
anything needs a **paired device**.

### What you can do without pairing

At home, a browser can see the container list **if it opened Glance by an IP
address, `localhost`, or a hostname you list**. If you use a hostname such as
`http://myserver:7070`, add it:

```json
"docker": { "hosts": ["myserver"] }
```

Without it, the control center says "Containers are shown at home, or on a paired
device", even though you are at home. This also protects against DNS tricks, so list
only names you control.

### Pairing a device, step by step

1. Open the control center and press **Pair this device**. Give it a name.
2. On the server, read the code: `journalctl -u homelab-screen -n 5`. You will see
   `PAIRING: "Your PC" (...) asks to pair. Code: 482 913, good for 5 minutes.`
3. Type the code in. The browser is paired until you remove it under **Devices**.

An already paired device can approve a new one instead (check that both screens
show the same four letters).

### The plain HTTP trap

**Pairing is refused over plain HTTP**, because anyone on the same Wi-Fi could copy
the token as it goes by. The usual home address, `http://192.168.x.x:7070` or
`http://myserver:7070`, is plain HTTP. You have three ways out:

- **Use HTTPS.** Your Cloudflare Tunnel hostname already is. From home it counts as
  "home" when your public IP matches, so pairing there works.
- **Open `http://localhost:7070`** on the server itself.
- **Accept the risk on a network only you use:** add `"allowHTTP": true` inside
  `docker`, restart the service, and pair over HTTP.

Passkeys work only over HTTPS or on `localhost`, never at an IP address. A passkey
is made for one hostname and works there only.

### What needs what

| Action | Needs |
|---|---|
| See containers, stats, setup notes, press "Don't show again" | being at home |
| Browse and download files | a paired device (at home) |
| Start, stop, restart, read logs (control center, or the 3-dots panel on the home page) | a paired device (at home) |
| Update, approve or remove devices, remove passkeys | a passkey check (at most once every 10 minutes per device) |
| Any action away from home | `"away": "passkey"` and a passkey check. With `"off"` (the default) you can only look |

The first passkey can be added only in the 15 minutes after a device was paired
(the button is offered then). To add the first one later, pair the device again.

### Odds and ends

- **Pairing is rate limited:** 5 wrong codes end a request, 10 across requests pause
  pairing for 15 minutes. The log says when.
- **Lost or retired device:** open the control center on another paired device,
  **Devices**, remove it. Its cookie stops working at once. With no paired device
  left, pair again with a code from the log.
- **Forget** on the current device signs it out.
- **Anyone who can read the server log can pair.** They could already do more.
- **Malware on a paired device** can use its cookie at home until you remove it.
  Passkeys keep it from updating anything or acting away from home.

## Updating containers from the page

The **Update** button on a container is always visible when an update is ready.
If it is pale, `docker.update` is empty, and pressing it shows the steps. To turn
it on:

1. Start the proxies, which includes the update proxy:
   `docker compose -f /usr/local/share/homelab-screen/docker-proxy.yml up -d`
2. In `/etc/homelab-screen/config.json`, inside `docker`, add
   `"update": "http://127.0.0.1:2377"`.
3. `sudo systemctl restart homelab-screen`.

How it behaves:

- Glance asks registries whether each image has something newer **at most once a
  day**, and when you press **Check again**. Docker Hub limits anonymous lookups.
- Updating pulls the new image, then replaces the container with one made the same
  way: name, volumes, ports, networks, environment and labels.
- **Glance's own Docker access, and containers sharing another container's network,
  cannot be updated from the page.** The page says so; use a terminal.
- Updating needs a passkey check ([above](#what-needs-what)).
- Images built locally, or pinned, show "built here or pinned" and are not offered
  an update.

## Widgets and keys

`url` is always as the **server** sees it (often `http://localhost:PORT`), not the
address you type in your browser. Keys stay on the server and never reach the page.

| App | Key from | Permissions and flags |
|---|---|---|
| Audiobookshelf | your user's API token | progress and history are that user's. `"player": true` lets the page play books and **writes to that user's listening history**; keep the public address behind a login |
| Immich | an **admin's** API key | `server.statistics`. For `"photos": true` also `memory.read` and `asset.view`. Only timeline pictures from "on this day" memories are shown. For `"background": true` also `asset.read` and `album.read`: favourites or one album, never archived, hidden or locked pictures |
| Jellyfin | Dashboard, API Keys | `"titles": true` shows what is playing, with artwork |
| Unsplash | unsplash.com/developers, **Access Key** | Only for the Background sheet. See [Unsplash backgrounds](#unsplash-backgrounds) |
| Jellyseerr, Overseerr, Seerr | Settings, General, API key of an **admin** | `"titles": true` shows titles, posters and **who asked** |

Gotchas:

- **`photos`, `background` and `titles` are off by default** because anyone who can open the page
  sees them. Turn them on only if that is fine for everyone who can reach it.
- **Jellyseerr posters:** your server fetches them from TMDB's public image host, so
  your browser never contacts TMDB. Without `titles` you still get the numbers and
  the weekly chart, but no names or pictures.
- **Jellyseerr wants an admin key** so the list of people can be read. With a normal
  user's key, expect the counts but probably no "Who asks".
- **A live tile turns plain when its app is down**, because stale numbers would
  mislead. The tile comes back when the app does.
- **Several copies of one app** (two Jellyfins): only the first gets the live tile.
- **Developing on a Mac:** the Server widget reads Linux's `/proc`, so it answers
  with an error off Linux. Everything else works.

## Files

Add folders to the config, restart, and a **Files** tile appears:

```json
"files": ["/srv/media", "/srv/backups"]
```

Paths must be absolute. It is read only by default: browse, preview and download. A
paired device is needed ([pairing](#controlling-containers-pairing)). To change
files too, see [Changing files](#changing-files).

**Glance can only read what its user can read.** It runs as `homelab-screen`, a
system user with no login. If a folder shows "Glance is not allowed to read this",
give that user access. Check first:

```bash
sudo -u homelab-screen ls /srv/media
```

If that fails, pick one:

- **Add it to the folder's group** (simple when your media has one):
  `sudo usermod -aG media homelab-screen && sudo systemctl restart homelab-screen`.
  Use the group that owns the files (`ls -ld /srv/media`).
- **Or grant it read access directly** with ACLs (needs the `acl` package):
  `sudo setfacl -R -m u:homelab-screen:rX /srv/media` and, for files added later,
  `sudo setfacl -R -d -m u:homelab-screen:rX /srv/media`.
- **Every folder above it must be enterable** (the `x` permission), for example
  `/srv` and `/srv/media`.

**Folders under `/home`:** the service is started with `ProtectHome=yes`, which
hides `/home` completely. To allow reading it, run `sudo systemctl edit
homelab-screen` and add:

```ini
[Service]
ProtectHome=read-only
```

then `sudo systemctl restart homelab-screen`. The service also needs to be able to
enter your home folder (`chmod o+x /home/you`, or an ACL for `homelab-screen`).
Prefer a media folder outside `/home` when you can.

What it will and will not do:

- **Symlinks** that stay inside a listed folder work. Ones that point outside are
  hidden and refused, so a link cannot be used to reach other parts of the disk.
- **Dot files** are hidden until you tick "Hidden files".
- **Big pictures** (over 4 MB) show an icon instead of a thumbnail, so a folder of
  photos does not load slowly. Open one to see it.
- **Text previews stop at 256 KB**; download the file for the rest.
- **Video plays only if the browser can decode it.** MP4 and WebM usually work; MKV
  and some codecs do not, and offer a download instead.
- **HTML files are shown as text** and never run.
- **Away from home** it follows the same rules as container actions: set
  `docker.away` to `"passkey"` and confirm with a passkey, or it is refused.

### Changing files

Off until you ask for it, one folder at a time. List the folder under `files` as
well, then again under `filesWritable`:

```json
"files": ["/srv/media", "/srv/inbox"],
"filesWritable": ["/srv/inbox"]
```

In that folder you get **Upload** (or drop files on the page), **New folder**, rename,
and delete. Everything else stays read only. It asks for the same standing as restarting
a container: a paired device, and the passkey check if you set one up.

- **Delete is a trash can.** The item moves to `.glance-trash` at the top of the folder.
  Open **Trash** to delete it for good. To get something back, move it yourself with
  `mv` over SSH. There is no restore button.
- **Nothing is overwritten.** Uploading a name that exists, or renaming onto one, is refused.
- **Two more things must allow it**, or you will see "Glance is not allowed to change this":
  1. The `homelab-screen` user needs write access, for example
     `sudo setfacl -R -m u:homelab-screen:rwX /srv/inbox` and, for files added later,
     `sudo setfacl -R -d -m u:homelab-screen:rwX /srv/inbox`.
  2. The service runs with `ProtectSystem=strict`, so the disk is read only to it. Allow the
     folder: `sudo systemctl edit homelab-screen`, add the lines below, then
     `sudo systemctl restart homelab-screen`.

     ```ini
     [Service]
     ReadWritePaths=/srv/inbox
     ```
- **Big uploads** go through your tunnel. Cloudflare's free plan stops a single request at
  100 MB, so use the local address at home for large files.

## Temperatures

The control center draws a ring for each temperature chip the kernel reports:
CPU, NVMe drives, drives, GPU, board and so on. Each is filled up to the limit the
chip itself reports and says Cool, Warm or Hot (Warm from 70% of the limit, Hot
from 85%). Chips that give no limit use 95° for a CPU, 75° for NVMe, 55° for a
drive, 90° for a GPU and 85° for anything else. The home Server tile shows the
sensor closest to its own limit, so a hot drive is not hidden by a cool CPU.

- **No temperatures?** The server has no readable sensors, which is common on virtual
  machines and some single-board computers. Check with
  `ls /sys/class/hwmon/*/name` and `cat /sys/class/hwmon/hwmon*/temp*_input`.
  Without a sensor there is nothing to draw.
- Sensors that read 0 or above 150° are treated as not wired up and skipped.
- **Alerts:** if you set `notify`, you are told when any sensor passes 85°C.

## Setup notes under the tiles

When the Docker read proxy is set up, a panel under the tiles points out:

- **"X may have the wrong port"**: a service's `local` URL uses a port its container
  does not publish. The note shows the likely fix. This is the usual reason an app
  shows as down when it is running. Fix the port in the config. These notes cannot
  be hidden, because they point at a real mistake.
- **"X isn't on this page"**: a container has a port open to the network but no
  tile. Press **Add to page** to put it on the page now, or **Copy config** to get a
  `services` entry for the config file, or:
- **Don't show again** for containers that are helpers, not apps. The server
  remembers it in `state.json`, so it holds on every device. **Show N hidden** lists
  them with **Show again** to undo it. Hidden containers still appear in the control
  center. Only someone at home can press it.

**Add to page** needs a paired device, because everyone sees the new tile. Glance works
out the address itself: the same host as your other apps, at the port the container
has open. The tile is named after the container ("open-webui" becomes "Open Webui")
and sits in the group "Other". It is kept in `state.json`, not the config file, so
the config is never rewritten. To rename it, give it a different group or an icon, put
a proper entry in `services` instead: the config's entry wins, and the added one is
ignored. To take one off, open its tile and press **Remove from page**. Tiles that
come from the config file have no such button.

Typical helpers: Nextcloud AIO's `nextcloud-aio-*` containers (apache, database,
redis and so on, which AIO manages itself), `flaresolverr`, and other background
workers. Containers on the host network publish no ports and are never listed.

## Tunnel, Home and Away

- **Cloudflare Tunnel:** point the public hostname at `http://localhost:7070`. If it
  points at a LAN IP, every visitor looks like they are away. This assumes
  `cloudflared` runs on the host or with host networking.
- **Put Cloudflare Access (or another login) in front of the public hostname.** Links
  and widgets have no login of their own, and anyone who can open the page sees
  widget data, outage history and container names.
- **Never port-forward 7070.** If the server has public IPv6, firewall the port.
- **How "home" is decided:** a direct visit from a private address, or through the
  tunnel from your home's public IPv4 or IPv6 /64, which the server learns from
  `cloudflare.com/cdn-cgi/trace` every five minutes.
- **A VPN or odd router** can fool it. Use the **Home / Away** switch at the top; the
  one that matches the detection goes back to automatic.
- **Public links are checked too**, so a dead tunnel shows up. This starts counting
  once a public link has answered the server once, because some routers cannot reach
  their own public address from inside.

## Troubleshooting

| You see | Cause | Fix |
|---|---|---|
| Unsure which version is installed | | The footer of the home page, or `homelab-screen -version` |
| Installer: "checksum mismatch" | Right after a release GitHub can briefly serve files from two different releases, or the download was cut short | Try again in a few minutes. The installer from v0.9.1 looks up the release once so it cannot mix them. Or name the version: `... \| sudo sh -s -- --version vX.Y.Z` |
| Service fails with `status=217/USER` | v0.1.1 used a service setting that clashed with its group | Upgrade to v0.1.2 or newer |
| Memory widget error, "No stats, see the log" | The Docker read proxy is not running | Start the proxies and set `docker.read` |
| An app is red but you know it runs | Wrong `local` port or address | Read the setup note, or `docker ps` for the real port |
| Control center: "Containers are shown at home, or on a paired device" | Opened by a hostname that is not listed, or through the tunnel | Open by IP, or add the name to `docker.hosts`, or pair |
| Pairing refused | Plain HTTP | HTTPS, localhost, or `docker.allowHTTP` |
| No pairing code | Read the wrong log, or no permission | `sudo journalctl -u homelab-screen -n 20` |
| Start, stop and restart buttons missing | `docker.control` is empty | Set it, restart |
| 3-dots panel offers "Pair this device" | This browser is not paired yet | Press it and follow the steps; it stays paired |
| Update button pale | `docker.update` is empty | [Steps above](#updating-containers-from-the-page) |
| Update asks for a passkey | By design | Add one right after pairing, over HTTPS or localhost |
| A tile shows plain numbers or nothing | Key missing, wrong `url`, or the app is down | Check `url` as the server sees it; read `journalctl` for the widget error |
| Jellyseerr desk empty | Wrong key or URL | The log names the failing call (`seerr ...`) |
| No temperatures | No readable sensors | [Temperatures](#temperatures) |
| Files: "Glance is not allowed to change this" | Write access is missing | [Changing files](#changing-files): ACL and `ReadWritePaths` |
| Files: "Glance is not allowed to read this" | The `homelab-screen` user lacks read access | [Files](#files): group or ACL, and `ProtectHome` for `/home` |
| Files: a folder is empty but should not be | Wrong permissions on a parent folder, or it is a symlink out | `sudo -u homelab-screen ls` the folder |
| Files tile missing | `files` is empty in the config | Add folders, restart |
| "isn't on this page" for a helper | It publishes a port | Press **Don't show again** |
| Background sheet has no "Immich photos" | `"background": true` is missing from the Immich widget | Add it and reload |
| Unsplash: "did not answer" | A wrong key (the Secret key does not work), or 50 requests used this hour | Use the Access Key; wait an hour; the log has the reason |
| Immich background says "did not answer" | The key lacks `asset.read` or `album.read` | Add them to the key; the log shows the failing call |
| Uploaded background gone | Another browser, or site data was cleared | Uploads live in each browser; add them again |
| Wrong links away from home | Tunnel points at a LAN IP, or VPN | [Tunnel, Home and Away](#tunnel-home-and-away) |
| Config error page | Unknown or misspelled key | The log names the file and key |

When reporting a problem, include `homelab-screen -version` and the last lines of
`journalctl -u homelab-screen -n 50`. Remove API keys first.

## Odd processes on the server

- **`coolforkit`, `coolforkit-ns`, `kit_spare_00N`:** Collabora Online, the office
  editor Nextcloud AIO can run as an optional container. The `kit_spare` ones are
  idle spares kept ready so documents open fast. They belong to the container, not
  to Glance. If you do not edit documents in Nextcloud, turn Collabora off in the
  AIO admin page and they go away.

---

Back to the [README](README.md).
