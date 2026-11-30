# homelab-screen

One page of links to self-hosted services. Picks local or public URLs per visitor.

## Configure

    cp config.example.json config.json

Set your LAN IP, ports and public hostnames. An empty `public` means local only.
An empty `local` always uses the public URL. Edits apply on page refresh.

## Run

    go run . -config config.json      # http://localhost:7070

## Install on the server (x86_64)

    GOOS=linux GOARCH=amd64 CGO_ENABLED=0 go build -o homelab-screen .
    scp homelab-screen config.json homelab-screen.service user@server:

Then on the server:

    sudo install -m755 homelab-screen /usr/local/bin/
    sudo install -Dm644 config.json /etc/homelab-screen/config.json
    sudo install -m644 homelab-screen.service /etc/systemd/system/
    sudo systemctl daemon-reload
    sudo systemctl enable --now homelab-screen

## Cloudflare Tunnel

- Point the public hostname at `http://localhost:7070`. The visitor IP header is
  trusted only from loopback, so a LAN IP here makes detection always say public.
  This assumes `cloudflared` runs on the host or with host networking.
- Put Cloudflare Access on that hostname. The app has no login of its own.
- Do not port-forward 7070. If the server has public IPv6, firewall the port.

## How detection works

- Direct visit from a private address: local.
- Through the tunnel: local if the visitor's IP is your home IPv4, or in your
  home IPv6 /64. The server learns these from `cloudflare.com/cdn-cgi/trace`
  every 5 minutes.
- Wrong guess (VPN and such): use the Auto / Local / Public switch.
