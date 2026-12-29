<h1 align="center">
  <img src="ui/favicon.svg" width="72" alt=""><br>
  Kiai
</h1>

<p align="center">Free downloader for <a href="https://osucollector.com">osu!Collector</a> collections.</p>

<p align="center">
  <a href="https://github.com/swamie/kiai/releases/latest/download/Kiai.exe"><b>Download for Windows</b></a>
  ·
  <a href="https://github.com/swamie/kiai/releases/latest">Linux and macOS</a>
</p>

![Collection page](screenshots/collection.png)

## Features

- Download a whole collection in one click
- Audio preview, cover and star rating for every map
- Skips maps you already own
- Saves straight to your osu! Songs folder
- Adds the collection to osu! stable
- About 13 MB of RAM, no installer, no startup entry

## Usage

1. Run `Kiai.exe`. It opens in your browser.
2. Paste a collection link, or pick one from Popular, New or Search.
3. Click **Download**.

Windows SmartScreen warns about unsigned files. Click **More info**, then **Run anyway**.

| Browse | Settings |
| --- | --- |
| ![Home page](screenshots/home.png) | ![Settings](screenshots/settings.png) |

## Notes

- **Site button:** the **Download maps** button on osucollector.com opens Kiai only on accounts with paid features. Other accounts paste the link.
- **Download location:** the osu! stable Songs folder if found, otherwise `Downloads/Kiai`. Change it in Settings. For osu! lazer, drag the files into the game.
- **osu! collections:** stable only. Close osu! first. Your old `collection.db` is backed up once as `collection.db.kiai-backup`.
- **Mirrors:** catboy.best, osu.direct, beatconnect.io, sayobot.cn.
- **Uninstall:** turn off the link option in Settings, quit, delete the file. Settings are in `%APPDATA%\Kiai`.
- **macOS:** no site button support. Paste the link.

## Build

Needs Go 1.26.8 or newer.

```
./build.sh
```

## Support osu!Collector

Kiai was made for fun. osu!Collector is what hosts the collections and keeps the site running, so if you use it a lot, [support its developers](https://osucollector.com) and get the official desktop app.

Kiai is unofficial and not affiliated with osu!Collector or osu!.
