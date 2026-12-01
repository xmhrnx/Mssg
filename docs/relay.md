# Running a mailbox relay

The relay holds messages for contacts whose phones are off or whose app is closed. It is
optional and doesn't change how Mssg works: messages, files and calls still go directly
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

The relay is one program with no dependencies. It serves HTTPS on any port you choose and
makes its own certificate; the app pins that certificate's fingerprint, so you need no
domain, no ports 80 or 443, and no certificate authority.

## Install (terminal only)

Copy the binary for your server's CPU (`uname -m`: `x86_64` is amd64, `aarch64` is arm64),
or build it with Go 1.26:

```sh
GOOS=linux GOARCH=amd64 CGO_ENABLED=0 go build -o mssg-relay ./cmd/mssg-relay
scp mssg-relay root@SERVER:/usr/local/bin/
```

On the server, pick a free port (8443 here) and open it in the firewall:

```sh
chmod +x /usr/local/bin/mssg-relay
ss -ltn | grep -q ':8443 ' && echo "8443 is taken, pick another"
ufw allow 8443/tcp            # or your firewall's equivalent, and the cloud provider's
```

Run it as a service (edit `-host` to your server's public IP or domain, `-addr` to the port):

```sh
cp deploy/mssg-relay.service /etc/systemd/system/
nano /etc/systemd/system/mssg-relay.service
systemctl daemon-reload && systemctl enable --now mssg-relay
```

Or try it first in the foreground (inside `tmux` or `screen` to keep it running):

```sh
mssg-relay -data ~/mssg-relay -addr :8443 -host 203.0.113.7
```

## Connect your phone

The relay prints a QR code and a link on start. To see them again at any time:

```sh
mssg-relay -data /var/lib/mssg-relay -addr :8443 -host 203.0.113.7 -link
```

In the app: **Settings → Mailbox relays → Scan the relay's QR code**, or paste the link
(`https://203.0.113.7:8443#p=…&t=…`) and tap **Add**. Scanning the terminal's QR code with the
phone's own camera works too: it opens Mssg and asks to add the relay. The relay's line turns
to *Connected*.

Your contacts don't need to do anything. Your relays travel in your invite QR codes and your
profile, and a contact without relays of their own uses yours (their settings say *Shared by
<your name>; follows their changes*). Set up the relay first, then invite people.

## Several relays, and changing servers

You can add more than one relay. Contacts leave messages in the first one that answers, and
your phone reads all of them, so if one server is down the next takes over.

To move to a new server, nobody needs to reconnect:

1. Install the relay on the new server and add it in Settings (keep the old one).
2. Your phone tells your contacts about it right away, directly or through the old relay;
   their phones follow.
3. After a few days, or once you've heard from everyone, remove the old one in Settings and
   shut it down.

If the old server is already gone, contacts learn the new relay the next time both phones
are online at the same moment.

## Options

| Flag | |
|---|---|
| `-addr :8443` | where to listen |
| `-host` | the public IP or name put in the link and QR code |
| `-data` | where the mailbox database, access token and certificate live |
| `-ttl 720h` | unfetched mail is dropped after this (30 days) |
| `-cert`, `-key` | use a certificate you already have (e.g. Let's Encrypt for a domain) instead of the relay's own; the link then has no fingerprint |
| `-plain` | plain HTTP, for running behind a proxy that does TLS |
| `-link` | print the QR code and link, then exit |

The access token is made on first run and kept in the data folder (or set
`MSSG_RELAY_TOKEN`). Deleting `cert.pem` and `key.pem` makes a new certificate, after which
everyone needs the new link; keep the data folder.

## What it does and doesn't do

- With the app closed nothing runs on the phone, so mail waits on the relay and arrives the
  moment the app opens, even if the sender's phone is off by then. On Android, **Stay online
  in the background** keeps the app running, so mail from the relay arrives within seconds,
  with a notification.
- A notification on a phone whose app is fully closed, and on iPhones in the background,
  would need push notifications (Firebase Cloud Messaging and Apple Push), which the relay
  could send. That isn't built yet.
- A clock means sending; a single tick means it's waiting in the mailbox; two ticks mean it
  reached the phone; blue ticks mean it was read. When neither the phone nor the relay can be
  reached, the message says **Not sent yet**: it's kept and retried on its own, at once when
  the app is opened again, until the relay or the phone confirms it. Tap it to retry now.
