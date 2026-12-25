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
- Persian text displays correctly.

## Not in the first version

Phone editing, sharing links outside the company, version history, editing other
formats (.doc, .odt, PDF and so on stay download-only), a separate Office page.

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

## Found in the test (ONLYOFFICE 10.0.0)

- Two people co-editing and saving worked; the test files kept tables, images,
  formulas, charts, dropdowns and conditional colouring.
- About 600 MB of memory with two users on small files; 3.1 GB on disk.
- Persian shows disconnected letters in Calibri, Cambria and Tahoma. Arial and
  DejaVu Sans are fine. New files avoid this through Arial. Existing files in
  the other fonts should be fixed in the container too, if a free font
  substitution can do it; if not, say so to the customer.
- The editor service restarted once about two minutes after first start and
  an open editor lost its connection.

## To check before calling it done

- Real company files, large spreadsheets, more than 20 people editing.
- The licence terms added in ONLYOFFICE 9.4 (attribution, logo) allow us to
  ship it as part of this product.
- Memory under real use, and the minimum server size we tell customers.
- The editor works through the platform's own address, over both HTTP on the
  LAN and HTTPS.
- Updating or restarting the module while files are open loses no changes.
- The first-start restart does not leave people disconnected.

## Left to the builder

Routing, how the backend and ONLYOFFICE reach each other, template files, the
editor page layout, and test structure.
