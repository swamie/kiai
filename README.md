# Kiai

Kiai is a free program that downloads the maps in an osucollector.com collection. It shows you the maps first, then saves them to your osu! Songs folder.

Kiai is unofficial. It is not made by osu!Collector or the osu! team.

## How to use it on Windows

1. Download `Kiai.exe` and double click it. The Kiai page opens in your browser.
2. Windows SmartScreen may warn you, because the file is unsigned. Click **More info**, then **Run anyway**.
3. Copy the link of a collection on osucollector.com. Paste it into the box on the Kiai page and click **Go**. You can also type a name there to search.
4. Look through the maps, then click the big button above the list, for example **Download 12 missing maps**.

If your osucollector.com account has the paid features, the **Download maps** button on the site opens the collection in Kiai. On other accounts that button does not open Kiai, so paste the link.

## What the buttons do

- **Download 12 missing maps** gets every map in the collection that you do not have yet. The arrow on a row gets only that map.
- **Cancel** stops the download. Maps that already finished stay on your disk.
- **Try failed again** tries to download the failed maps one more time.
- **Add to osu! collections** puts the collection in your osu! stable collection list.
- **Settings** has the Songs folder, the number of downloads at the same time, and **Skip videos for smaller downloads**. Kiai starts with 6 downloads at the same time and skips videos.

## Where the maps go

If you have osu! stable, Kiai looks for its Songs folder and saves the maps there. Press F5 in song select to load them.

If Kiai does not find that folder, it saves the maps to a `Kiai` folder in Downloads. For osu! lazer, drag the files from there into the game.

You can change the folder under **Songs folder** in **Settings**.

The maps come from mirrors, which are sites that keep copies of osu! maps. Kiai uses catboy.best, osu.direct, beatconnect.io and sayobot.cn. If one mirror fails, Kiai tries the next.

## Adding the collection to osu!

This works with osu! stable only. The button is hidden if Kiai does not find osu! stable.

1. Close osu!. If it is open, it erases the new collection when it closes.
2. Click **Add to osu! collections**.
3. Start osu! and press F5 in song select.

The first time you do this, Kiai copies your old `collection.db` to `collection.db.kiai-backup` in the same folder. It never replaces that copy.

## When it runs

Kiai never starts with your computer. After you close its tab, it finishes your downloads and closes about 45 seconds later. To close it right away, click **Quit Kiai** in **Settings**. That also stops the download.

## How to remove it

1. In **Settings**, turn off **Open links from osucollector.com with Kiai**. Then click **Quit Kiai**.
2. Delete `Kiai.exe`.
3. To delete your settings too, delete the `%APPDATA%\Kiai` folder.

You can also turn the links off by running `Kiai.exe --unregister` in a command prompt.

## Linux and macOS

On Linux, run `chmod +x kiai-linux`, then `./kiai-linux`. Links from osucollector.com need `xdg-utils`.

On macOS, use `Kiai-mac-arm64` for Apple silicon or `Kiai-mac-intel` for an Intel Mac. Run `chmod +x` on the file first. Kiai cannot open links from osucollector.com on macOS yet, so paste the link into Kiai.

## Build from source

Install Go 1.26.8 or newer, then run this in the project folder:

```
./build.sh
```

It writes `Kiai.exe`, `kiai-linux`, `Kiai-mac-arm64` and `Kiai-mac-intel` to the `dist` folder.
