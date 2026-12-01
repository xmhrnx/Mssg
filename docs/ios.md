# Building for iPhone and TestFlight

iPhone builds need a Mac with Xcode. You don't need one yourself: the
`.github/workflows/testflight.yml` workflow builds the app on GitHub's Mac runners and
uploads it to TestFlight. You need a paid Apple Developer account (99 USD a year).

## 1. On the Apple Developer site (developer.apple.com → Account)

1. **Identifiers → +** → App IDs → App. Description `Mssg`, Bundle ID **Explicit**:
   `app.mssg.messenger`. Leave the capabilities as they are. Register.
2. **Certificates → +** → **Apple Distribution**. It asks for a certificate signing request:
   on a Mac, Keychain Access → Certificate Assistant → Request a Certificate From a
   Certificate Authority → "Saved to disk". Without a Mac:
   ```sh
   openssl req -new -newkey rsa:2048 -nodes -keyout dist.key -out dist.csr -subj "/CN=Mssg Distribution"
   ```
   Upload `dist.csr`, download `distribution.cer`, then make the .p12:
   ```sh
   openssl x509 -inform der -in distribution.cer -out dist.pem
   openssl pkcs12 -export -legacy -inkey dist.key -in dist.pem -out dist.p12   # pick a password
   ```
   (Drop `-legacy` if your openssl doesn't know it.)
3. **Profiles → +** → Distribution → **App Store Connect**. App ID `app.mssg.messenger`, the
   certificate from step 2. Name it `Mssg App Store`. Download `Mssg_App_Store.mobileprovision`.
4. Your **Team ID**: Account → Membership details (10 characters).

## 2. On App Store Connect (appstoreconnect.apple.com)

1. **Apps → + → New App**: platform iOS, name `Mssg` (if taken, anything you like, such as
   `Mssg Messenger`), language, bundle ID `app.mssg.messenger`, SKU `mssg`, Full Access.
2. **Users and Access → Integrations → App Store Connect API → Team Keys → +**: name `CI`,
   access **App Manager**. Download the `.p8` file (only once!). Note the **Key ID** and the
   **Issuer ID** shown above the list.

## 3. In the GitHub repository (Settings → Secrets and variables → Actions → New secret)

| Secret | Value |
|---|---|
| `IOS_CERT_BASE64` | `base64 -i dist.p12` (macOS) or `base64 -w0 dist.p12` (Linux) |
| `IOS_CERT_PASS` | the .p12's password |
| `IOS_PROFILE_BASE64` | `base64 -w0 Mssg_App_Store.mobileprovision` |
| `IOS_TEAM_ID` | your Team ID |
| `ASC_KEY_ID` | the API key's Key ID |
| `ASC_ISSUER_ID` | the Issuer ID |
| `ASC_KEY_P8_BASE64` | `base64 -w0 AuthKey_XXXXXXXXXX.p8` |

## 4. Build and upload

Actions → **TestFlight** → **Run workflow** (or push a tag such as `v1.2.0`). It takes about
15 minutes. Then in App Store Connect → your app → **TestFlight**:

1. The build appears after Apple processes it (5–30 minutes; you get an email).
2. **Missing Compliance → Manage**: the app uses encryption. Answer that it uses standard
   encryption algorithms (Noise, TLS, X25519/ChaCha20), not proprietary ones, and isn't
   only Apple's. For distribution in or from the US this falls under the mass-market
   exemption; Apple may ask for the annual self-classification report, which is an email to
   the US Bureau of Industry and Security.
3. **Internal Testing → +** → create a group, add yourself (your Apple ID must be a user in
   Users and Access), and add the build. Install **TestFlight** from the App Store on your
   iPhone and accept the invite.

External testers (your mom, with her own Apple ID) need a quick Beta App Review: **External
Testing → +**, add the build, fill in the test information, and submit.
