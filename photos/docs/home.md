+++
URL = ""
Title = "Cogent Photos"
+++

<img src="icon.svg" alt="Cogent Photos icon" width="128">

**Cogent Photos** is an app for your library of photos and videos, for macOS, Windows, and Linux, built with Cogent Core. Your photos are kept as ordinary files in a folder on your computer, named by the dates they were taken, and organized with tags, which can be in groups, such as the years. You can import photos from your phone or camera, from folders, and from Google Photos, and back them up to Google Photos, with an album for each tag.

## The library

The library is a folder, `~/Pictures/CogentPhotos` by default (the **Library** setting), with these folders in it:

- **All**: the photos and videos, each named by the date and time it was taken, as `img_2026_11_21_19_46_22_n0.heic` for a photo and `vid_…` for a video. The `n0` tells apart those taken in the same second.
- **Trash**: the photos in the trash, which are deleted for good after 30 days.
- **Originals**: the original files of photos that were edited, as on a phone, whose edited versions are in All.
- **Live**: the videos of Live Photos, named as their photos with `liv_` in place of `img_`.

The information about the photos, such as their tags and descriptions, is in `photos.db` in the library, with the search index in `search.bleve`. The thumbnails are in the cache folder of your user account, and are made again as needed.

You can add photos by putting their files in All, and then choosing **Rescan** in the **File** menu of the toolbar, which also finds the files that were changed or deleted. Photos and videos of any of the usual kinds can be in the library: JPEG, HEIC, PNG, GIF, TIFF, BMP, and WebP photos, and MOV, MP4, and other videos. Videos need [FFmpeg](https://ffmpeg.org) to be installed (as with `brew install ffmpeg` on macOS), for their dates, thumbnails, playing them, and rotating them.

## Layout

The window has three panels, side by side, which you can resize by dragging the dividers between them:

- **Tags** (left): **All**, **Trash**, and **Originals** (when there are any) at the top, with the number of photos in each, and then the tree of tags and their groups. Click one to show its photos.
- **Photos** (middle): the photos of the tag shown, as a grid of thumbnails, with the search field and the **Go to** button above them, the size of the thumbnails, and the order of the photos: **NewestFirst** or **OldestFirst**.
- **Photo** (right): the current photo, as large as the panel allows, or the video, playing, with a line of information about it below it. The **Live** button plays the video of a Live Photo.

Click a photo to select it, and `Shift` or `Command` and a click to select several. The actions of the toolbar and of the context menu (right-click) act on the selected photos. Double-click a photo, or press `Return`, to open it in a window of its own, as large as the screen allows, where the left and right arrow keys go to the previous and next photos.

To view a tag (or All, Trash, Originals, or a group) in a tab of its own, as in a browser, Command+click it, or choose **View in new tab** in its context menu, and close the tab with its ×. Clicking a tag goes to its tab, if it has one, and otherwise shows it in the first tab, so that you can go back and forth between tags, and between them and the photos nearby. The search applies to all of the tabs.

Each tag remembers where you were in its photos: the scroll position and the current photo, for when you show it again, also when the app starts again.

## Tags

A photo can have any number of tags. A tag can be in a group, which can be in another one, as `2017/Kyoto` or `People/Family/Alice`, shown as the branches of the tree of tags. A tag that starts with a year, as `2026 Groningen`, is put in the group of that year (`2026/Groningen`). The groups of years are first, the newest first, and can be opened and closed.

- **Tag** (`Control+T` or `Control+O`): adds a tag to the selected photos, chosen from the tags, or a new one, with its group. The dialog starts with the tag you chose last, so that you can tag more photos with it with just `Return`.
- **Untag**: removes the tag shown from the selected photos.
- Drag photos onto a tag in the tree to tag them with it, onto **Trash** to move them to the trash, or onto **All** to restore them from the trash.
- Drag tags and groups in the tree onto a group to move them into it.

The context menu of a tag has **Rename tag** and **Delete tag** (which removes it from its photos, not the photos), and that of a group **New group**, **Rename group** (which can also move it into another group), and **Delete group** (which moves the tags in it up into the group it is in).

## Search and go to

Type in the search field (`Command+Alt+F`) to show the photos of the tag shown that match all of its words. Words match the start of the words in the tags, descriptions, the dates (as `2017`, `february`, or `sunday`), the cameras, the names of the files, and `video` or `photo`, as `kyoto 2017`. A word or a "phrase" after a field name and a colon matches only in that field: `tag:`, `doc:` (the description), `when:`, `camera:`, `kind:`, or `name:`, as `doc:sunset`, and a `-` before a term shows the photos that do not match it, as `-tag:kyoto`.

Click **Go to** (`Control+J`) to go to the first photo taken on a date, in the order of the photos, or the next one after it if none was taken on that day.

## Actions on photos

The toolbar and the context menu of the photos have these actions:

- **Info**: shows the information about the current photo, with all of the metadata of its file. You can edit its description and tags there.
- **Map**: shows where the photo was taken in Google Maps.
- **Photos nearby**: shows the photos taken near the current photo in a tab of their own, with a slider for the radius.
- **Show in All**: shows the current photo in All, with the photos taken at about the same time around it.
- **Open**: opens the photo in its default app, as for editing it. When the photo shown is changed by another app, as when you edit it in Preview, it and its thumbnail are updated within a couple of seconds. **Rescan** finds the other photos that were changed.
- **Duplicate** (`Alt+D`): adds copies of the photos, each after its photo, with its tags, description, and place, as for editing one while keeping the other. The copies are selected.
- **Rotate left** (`Command+L`) and **Rotate right** (`Command+R`): rotate the photos, writing the rotation into the metadata of their files (for JPEG and HEIC photos), without changing the images themselves, so that nothing is lost, and other apps show them rotated too.
- **Set date**: sets the date the photos were taken, as for scans of old photos, which renames them by it. Each photo after the first can be taken a number of days and minutes after the one before it, to keep them in order.
- **Save metadata**: writes the dates and rotations of the photos (or of all of them) into the metadata of their files where they differ, so that other apps, as Google Photos, show them too. Setting the date and rotating JPEG and HEIC photos write them already. Other kinds of files can be converted to JPEG, with the original files kept in `Trash/Converted`.
- **Trash** (`Delete`): moves the photos to the trash, with the videos of Live Photos. In the Trash, **Restore** moves them back, and **Empty trash** deletes all of them for good.

Drag photos to the Finder, the desktop, or another app to copy their files there.

## Importing photos

The **File** menu of the toolbar has the actions for importing, and for Google Photos. While an import or a sync runs, its **Cancel** is on the toolbar too.

- **Import from camera**: imports the new photos and videos from a phone or camera connected with a cable (on macOS). An iPhone must be unlocked and trust the Mac, and an Android phone must be set to PTP (Transfer photos) in its USB notification. Only the photos not imported before are imported, even if they were deleted here since. The edits of photos made on an iPhone are imported in place of their originals, which are put in Originals, and newer edits replace older ones. Of bursts, only the picked photos are imported, or all of them if none were picked, and Live Photos are imported with their videos. **Cancel** stops importing, and importing again goes on with the rest.
- **Import folder**: imports the photos in a folder, copying or moving them, with a tag, if any.
- Drop photos and videos, or folders of them, on the window, as from the Finder or a web browser, to add copies of them, with the tag shown, if any, or with the tag they are dropped on.

Photos that are in the library already, with the same date and file, are not imported again.

## Google Photos

Cogent Photos signs in to Google in your browser, with its own client registered with Google, which is built into the app. To use a client of your own instead, set the environment variables `GOOGLE_OAUTH2_CLIENT_ID` and `GOOGLE_OAUTH2_CLIENT_SECRET`. Since March 2025, Google does not let apps list or delete the photos in Google Photos, other than those they uploaded, which limits what can be done. These are in the **File** menu:

- **Sync from Google Photos**: adds photos from Google Photos, as those of a phone that backs up to it. You pick them in Google Photos in your browser, the newest first, and those not here already are downloaded. Google does not give apps the locations of photos picked this way.
- **Compare with Google Takeout**: compares Google Photos with the library, with an export of it from [Google Takeout](https://takeout.google.com): choose the folder with its zip files, or where you unzipped them. It shows how many photos are not here, by year, with a list of them, and imports them: their edited versions, with the originals in Originals, the videos of Live Photos, and their descriptions and locations from the export, with tags for their albums if you want. Photos shared with you by others are in the export too, as albums.
- **Backup to Google Photos**: backs up the photos to Google Photos, with an album for each tag, which you can share there. It uploads the photos not backed up yet, and those changed since, as when rotated, and updates the albums. Photos in the trash here, and the old versions of those changed, are put in the **GoogleTrash** album there, for you to delete there by hand, since apps cannot delete photos in Google Photos. Google allows about 9,000 photos a day to be backed up: backing up again goes on from where it stopped. **Backup selected**, in the context menu, backs up only the selected photos, as for trying it with a few.

The **BackupAccounts** setting can back up the photos to several Google accounts by their dates, as one account for the photos up to a day and another for those after: each account has a **From** and a **To** date, which are included, and a blank one means no limit. With no backup accounts, the photos are backed up to the **GoogleAccount**, the account chosen when you first sign in.

Photos that Google Photos already has, as those backed up by your phone, are not uploaded again, but Google does not let apps add them to their albums. For the albums to have all of their photos, you can import what Google Photos has with Takeout, delete the photos there, and back up the library, and from then on import the photos from your phone here, and back them up from here.

See the [privacy policy](https://cogentcore.org/cogent/photos-privacy) of Cogent Photos for what it does with the data of your Google account.

## Keyboard shortcuts

These are the default shortcuts of the main window:

- `Control+T` or `Control+O`: tag.
- `Command+L` and `Command+R`: rotate left and right.
- `Delete`: move to the trash. `Alt+D`: duplicate.
- `Return`: open the photo in its own window.
- `Command+Alt+F`: search. `Control+J`: go to a date.
- `Command+Alt+L`: play the video of a Live Photo.
- `Command+=` and `Command+-`: make the thumbnails larger or smaller.
- `Control+Tab` and `Control+Shift+Tab` (or `Control+X o` and `Control+X p` with the Emacs key map): move the keyboard focus to the next or previous panel: the tags, the photos, and the photo shown.

In the photos, the arrow keys, `PageUp`, `PageDown`, `Home`, and `End` move the current photo, with `Shift` to select those in between, and `Command+A` selects all of them. In the photo shown, the arrow keys go to the previous and next photos. While you type in the search field, the keys without `Command` edit the text.

To change the shortcuts, open the settings and edit **Keys**. The shortcuts are also shown in the menus.

`Command` is the Command key on macOS and the Control key on other platforms.

## Settings

To open the settings, click the settings button (the gear) in the toolbar. The Photos settings are:

- **Library**: the folder of the library. The app must be started again for a change to take effect.
- **Sort**: the order of the photos, by the date they were taken.
- **ThumbSize**: the size of the thumbnails.
- **GoogleAccount**: the Google account of Google Photos, for Sync, and for Backup without backup accounts.
- **BackupAccounts**: the Google accounts the photos are backed up to, by their dates.
- **Keys**: the keyboard shortcuts.

The settings are saved in the `settings.toml` file in the Cogent Photos folder of your app data folder (`~/Library/Cogent Photos` on macOS).
