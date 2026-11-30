# homelab-screen

One page for self-hosted services: links that switch between local and public
URLs per visitor, live widgets, and container start/stop.

## Configure

    cp config.example.json config.json

Set your LAN IP, ports and public hostnames. An empty `public` means local only.
An empty `local` always uses the public URL. Edits apply on page refresh.

## Run

    go run . -config config.json      # http://localhost:7070

Needs Go 1.25 or newer. The server widget reads `/proc`, so it works on Linux only.

## Widgets

Each has an on/off box, remembered per browser. Off means no fetching. An app
widget appears once its `url` and `key` are both set. `url` is as seen from the
server.

| Widget | Key to use |
|---|---|
| Server | none |
| Audiobookshelf | API key or token of your user. Listening time is that user's |
| Immich | API key of an admin, with the `server.statistics` permission |
| Jellyfin | Dashboard, API Keys |

## Container start/stop

Off until `docker.password` (10+ characters) is set. Then open the dashboard by
the server's LAN IP and follow "Manage containers". Any username works. Only
containers named in a service's `container` field are listed or controllable.

Start the two socket proxies on the server:

    docker compose -f docker-proxy.yml up -d

Know the limits:

- Controls are refused through the tunnel or any proxy, and for hostnames. Use
  `http://<LAN IP>:7070`.
- That is plain HTTP, so the password is readable by someone sniffing your LAN.
  Do not reuse an important one.
- The proxies listen on loopback without auth. Any process on the server,
  including host-network containers, can start and stop containers through them,
  and can read container details, environment variables included.
- Stopping one container of a multi-container app (Immich) stops only that one.
  Leave Nextcloud AIO to its own admin panel.

## Install on the server (x86_64)

    GOOS=linux GOARCH=amd64 CGO_ENABLED=0 go build -o homelab-screen .
    scp homelab-screen config.json homelab-screen.service docker-proxy.yml user@server:

Then on the server. The config holds keys, so only root and the service read it:

    sudo groupadd --system homelab-screen
    sudo install -m755 homelab-screen /usr/local/bin/
    sudo install -d /etc/homelab-screen
    sudo install -m640 -g homelab-screen config.json /etc/homelab-screen/config.json
    sudo install -m644 homelab-screen.service /etc/systemd/system/
    sudo systemctl daemon-reload
    sudo systemctl enable --now homelab-screen

Delete the copy of `config.json` left in your home directory.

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
- Wrong guess (VPN and such): use the Auto / Local / Public switch.
