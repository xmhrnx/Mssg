# Running a mailbox relay

The relay holds messages for contacts whose phones are off or whose app is closed. It is
optional and it doesn't change how Mssg works: messages, files and calls still go directly
between phones whenever both are online. Only when a phone can't be reached does the sender
leave small frames in the recipient's mailbox:

- text messages (emoji included),
- **the record of a file**: name, type, size, hash and a small preview, never the file. The
  recipient downloads the file from the sender's phone the next time both are online; the app
  starts that by itself,
- delivery and read receipts, profile updates and invite handshakes.

Every frame is signed by the sender and sealed to the recipient's key (X25519, NaCl sealed
box). The relay sees an opaque blob, the recipient's peer ID and the time. Only the
recipient can fetch their mailbox: each fetch is signed with their key.

## Run it

You need Go 1.26 on the build machine, a server with a public IP, and a domain name pointing
at it (an A record such as `relay.example.com`).

```sh
# build (any machine; pick the server's architecture)
GOOS=linux GOARCH=amd64 CGO_ENABLED=0 go build -o mssg-relay ./cmd/mssg-relay
scp mssg-relay root@server:/usr/local/bin/

# on the server: an access token, so only your contacts can leave mail
echo "MSSG_RELAY_TOKEN=$(openssl rand -hex 24)" > /etc/mssg-relay.env
chmod 600 /etc/mssg-relay.env
cat /etc/mssg-relay.env    # you'll type this token into the app once

# install the service (edit the domain in it first)
cp deploy/mssg-relay.service /etc/systemd/system/
sed -i 's/relay.example.com/YOUR.DOMAIN/' /etc/systemd/system/mssg-relay.service
systemctl daemon-reload && systemctl enable --now mssg-relay
curl https://YOUR.DOMAIN/healthz   # ok
```

With `-domain` the relay gets its own Let's Encrypt certificate: ports 80 and 443 must reach
it. If a web server (Caddy, nginx) already owns those ports, run it without `-domain` on
`-addr 127.0.0.1:8080` and proxy `https://relay.your.domain` to it; give the proxy a read
timeout over 60 seconds, since the app holds a request open for 25 seconds waiting for mail.

Docker instead of systemd:

```sh
docker build -f deploy/Dockerfile -t mssg-relay .
docker run -d --restart=always -p 80:80 -p 443:443 -v mssg-relay:/data \
  -e MSSG_RELAY_TOKEN=... mssg-relay -domain YOUR.DOMAIN
```

Flags: `-ttl` (unfetched mail is dropped after it, 30 days by default), `-data` (where the
database and certificates live).

## Set up the app

On your phone: **Settings → Mailbox relay**, enter `https://YOUR.DOMAIN` and the token, tap
**Save relay**. The status line should turn to *Connected*.

Your contacts don't need to do anything. Your address travels in your invite codes and
profile, and a contact without a relay of their own adopts yours as their mailbox (their
settings then say *Using <your name>'s relay*). So invite your mom after saving the relay,
or, if she's already a contact, the next time you're both online her app picks it up.

## What it does and doesn't do

- With the app closed nothing runs on the phone, so mail waits on the relay and arrives the
  moment the app opens, even if the sender's phone is off by then. On Android, **Stay online
  in the background** keeps the app running, so mail from the relay arrives within seconds
  with a notification.
- A notification on a phone whose app is fully closed, and on iPhones in the background,
  would need push notifications (Firebase Cloud Messaging and Apple Push), which the relay
  could send. That isn't built yet.
- A single tick on a message means it's waiting in the mailbox; two ticks mean it reached
  the phone; blue ticks mean it was read.
