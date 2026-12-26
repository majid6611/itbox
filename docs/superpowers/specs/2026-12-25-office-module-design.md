# Office module: edit company files together in the browser

Approved in conversation on 25 December 2026.

## Why

Customers (small companies with no IT person) need to edit shared company files
together. Today they can only download a file, change it and upload it again.

## Goals

- Open a Word, Excel or PowerPoint file from the Files page and edit it in the browser.
- Several people opening the same file edit it together.
- Create a new blank document, spreadsheet or presentation.
- Same login and same folder permissions as the Files page today.

## Not in the first version

Phone editing, sharing links outside the company, version history, editing other
formats (.doc, .odt, PDF and so on stay download-only), a separate Office page,
fixing Persian display in existing documents (not important for now).

## It has failed if

- Anyone's changes are silently lost.
- Someone can open or save a file they could not reach on the Files page.
- The administrator has to configure anything beyond pressing Install.

## Approaches

| Approach | Trade-off | |
|---|---|---|
| Edit button on the existing Files page | Small; reuses its permissions | **Chosen** |
| Separate Office page with its own file list | Duplicates the Files page and its permissions | Rejected |

Engine: ONLYOFFICE, tested first. Collabora was not tested; its maker does not
recommend the free edition for business use. We do not write an editor. The
editor is ONLYOFFICE's own screen inside our page, a deliberate exception to
"build our own UI".

## Design

**Module.** `office`, in Docker like the other modules, with a pinned
ONLYOFFICE image, a memory ceiling and capped logs. It needs Shared files
(`fileshare-webdav`) and cannot be installed without it. No settings. Its
secret key is generated at install.

**Opening.** On the portal Files page, `.docx`, `.xlsx` and `.pptx` files open
the editor. Download stays available. Without the module, the page is unchanged.

**New.** A New button creates a blank file in the current folder, using our own
blank templates with Arial as the font. An existing name gets a number, as
uploads do now.

**Saving.** The platform backend hands ONLYOFFICE the file and writes the result
back to the shared drive, through the same access checks as the Files page.
Every request from ONLYOFFICE is verified with the signed key, and the file and
person it applies to come from data the backend signed, never from the browser.

**Changed elsewhere.** If the file was changed, moved or deleted (mapped drive,
upload) while open in the editor, the editor's version is saved next to it as a
numbered copy. Nothing is overwritten or recreated in its place silently.

**Languages.** The editor follows the person's language, or English where
ONLYOFFICE lacks it.

## Found while building (ONLYOFFICE 10.0.0)

- **Unsaved typing is only in the editor's memory.** The free edition has no
  database, so a restart lost it. The platform now asks for a save of every
  open document once a minute, and before it stops the module. A crash, reboot
  or power cut can still lose about the last minute.
- The editor rebuilt its font list after starting and then restarted itself.
  The list is now built before it starts: about 2 minutes on a new install or
  update (on a developer laptop), 14 seconds after a reboot.
- About 280-600 MB of memory with a few users; 3.1 GB on disk. Ceiling 2 GB.
- No limit on people editing: the server reports none. 22 editors at once could
  not be tried, the test laptop's browser ran out of memory first.
- Persian shows disconnected letters in Calibri, Cambria and Tahoma. New files
  use Arial; existing files are left as they are.
- An empty (0 byte) document opens as a blank one, as Windows creates them.
- A shared document is saved with the rights of anyone in it who may still use
  its folder. Only when nobody may does it go to one person's own folder.
- If the last person closes while the share can't be written, the platform
  keeps the document in its database and retries every minute. Only the server
  log shows that it is waiting.
- Someone disabled, deleted or moved to another group is put out of open
  documents within about a minute.

## Licence

AGPLv3 with added terms (`LICENSE.txt` in the image). We ship the image
unchanged. We must keep its notices and attribution; we get no right to its
name or logo, and the server reports rebranding as not allowed. So the
ONLYOFFICE logo stays, and the editor must not be presented as our own. If we
ever modify it, we must mark it as modified and publish the source. This is a
reading of the text, not legal advice.

## Still to check

- Real company files and large spreadsheets.
- Memory with many people at once, on the smallest server we sell, and from
  that the minimum size we tell customers.

## Left to the builder

Routing, how the backend and ONLYOFFICE reach each other, template files, the
editor page layout, and test structure.
