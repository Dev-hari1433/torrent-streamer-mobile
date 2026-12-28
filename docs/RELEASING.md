# Releasing

A tag such as `v1.0.0` starts `.github/workflows/release.yml`. It checks the version and the signing key, runs every test of the CI, builds and signs both APKs, checks them, and publishes a GitHub Release with:

- `torrent-streamer-v1.0.0-arm64-v8a.apk`, for phones
- `torrent-streamer-v1.0.0-universal.apk`, which also runs on x86_64 emulators and Chromebooks
- `torrent-streamer-v1.0.0-source.tar.gz`, the complete source that the GPL asks for
- `SHA256SUMS.txt`

## 1. Once: make the signing key

This takes less than two minutes. You need `keytool`, which comes with any JDK and with Android Studio (in its `jbr/bin` folder).

**Make the key.** Run this outside the repository. It asks for a password twice; choose a long one.

```bash
keytool -genkeypair -keystore torrent-streamer.jks -storetype PKCS12 \
  -alias torrent-streamer -keyalg RSA -keysize 4096 -validity 10950 \
  -dname "CN=Torrent Streamer"
```

**Turn it into text:**

```bash
base64 -w0 torrent-streamer.jks > torrent-streamer.txt     # Linux
base64 -i torrent-streamer.jks -o torrent-streamer.txt     # macOS
```

```powershell
[Convert]::ToBase64String([IO.File]::ReadAllBytes("$PWD\torrent-streamer.jks")) | Set-Content -NoNewline torrent-streamer.txt   # Windows
```

**Add four secrets** on GitHub, under [Settings, Secrets and variables, Actions](https://github.com/Dev-hari1433/torrent-streamer-mobile/settings/secrets/actions), with "New repository secret":

| Name | Value |
|---|---|
| `KEYSTORE_BASE64` | The contents of `torrent-streamer.txt` |
| `KEYSTORE_PASSWORD` | The password |
| `KEY_ALIAS` | `torrent-streamer` |
| `KEY_PASSWORD` | The same password. A PKCS12 keystore has only one |

**Keep `torrent-streamer.jks` and the password in a safe place, such as a password manager, and delete `torrent-streamer.txt`.** Android only installs an update that is signed with the same key. If the key is lost, everyone has to uninstall the app first. If someone else gets it, they can make updates that phones accept.

## 2. Try it without publishing

On the [Release workflow](https://github.com/Dev-hari1433/torrent-streamer-mobile/actions/workflows/release.yml) page, choose "Run workflow" and leave "Publish" off. The signed files are then attached to the run as `release`. The button appears once the workflow is on `main`.

## 3. Release

1. In `android-app/app/build.gradle.kts`, set `versionName` to the new version and raise `versionCode` by one. Android refuses an update with a lower `versionCode`. Merge that to `main`. For 1.0.0 both are already set.
2. Tag it:

   ```bash
   git switch main && git pull
   git tag v1.0.0 && git push origin v1.0.0
   ```

The release appears after about 45 minutes. A version with a suffix, such as `1.1.0-beta.1`, is marked as a pre-release.

## If it stops

| Message | What to do |
|---|---|
| "These repository secrets are not set" | Add the ones that it names |
| "KEYSTORE_BASE64 is not valid base64" or "is not a keystore" | Copy the whole text again, in one line |
| "The keystore has no key with the name in KEY_ALIAS" | `keytool -list -keystore torrent-streamer.jks` shows the name |
| "The tag is …, but versionName … is …" | Delete the tag with `git push --delete origin v1.0.0`, change the version, and tag again |
| A test fails | Nothing was published. Fix it, move the tag to the new commit, and push the tag again |

## Installing over a test build

The APKs from pull requests are signed with a debug key that changes with each build machine. Uninstall such a build before installing a release or another test build. The app keeps nothing except its settings.
