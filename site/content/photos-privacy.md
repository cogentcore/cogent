+++
Title = "Cogent Photos privacy policy"
+++

**Cogent Photos** is a free and open source app for your library of photos, made by the Cogent Core project, that runs on your own computer. This policy describes what it does with your data, including the data of your Google account.

## What the app accesses

When you use the Google Photos features of Cogent Photos (Sync and Backup), you sign in with Google in your browser and allow the app to:

- download the photos and videos that you pick in Google Photos (the `photospicker.mediaitems.readonly` scope), to add them to your library;
- upload your photos and videos to your Google Photos, and make albums of them (the `photoslibrary.appendonly` scope);
- read and change the photos and albums that the app uploaded and made (the `photoslibrary.readonly.appcreateddata` and `photoslibrary.edit.appcreateddata` scopes), to keep them up to date with your library, as their albums and descriptions;
- know your email address and name (the `openid`, `email`, and `profile` scopes), to back up to the right accounts.

The app uses this access only to provide these features, when you use them. It cannot see or change the other photos in your Google Photos.

## Where your data is kept

Everything stays on your computer. Your photos, the information about them, such as their tags and descriptions, and the record of what was backed up are kept in the folder of your library and the app data folder of your user account. The sign-in token from Google is kept in the keychain of your system. The app talks only to Google, for signing in and for Google Photos.

Cogent Photos has no servers of its own, and the Cogent Core project does not receive, collect, store, or see any of your data. Nothing is sold, shared with others, used for advertising, or used to train AI models. The app has no analytics or tracking.

## Google user data

Cogent Photos' use and transfer of information received from Google APIs adheres to the [Google API Services User Data Policy](https://developers.google.com/terms/api-services-user-data-policy), including the Limited Use requirements.

## Removing your data

You can revoke the access of the app at any time on the [third-party connections page](https://myaccount.google.com/connections) of your Google account. The photos backed up to Google Photos stay there until you delete them there. Deleting the app data folder of Cogent Photos deletes its settings and its record of the backups; your photos stay in the folder of your library until you delete them.

## Changes and contact

Changes to this policy are made on this page, and are in the history of the [source code of the website](https://github.com/cogentcore/cogent). For questions, open an issue at [github.com/cogentcore/cogent](https://github.com/cogentcore/cogent/issues).
