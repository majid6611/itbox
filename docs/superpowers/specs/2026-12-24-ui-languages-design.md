# UI languages: design

## Intent

Companies whose staff don't work in English should be able to use the platform. The installer picks the company's default language, the admin can change it in Settings, and each person can choose their own.

## Goals

- English, French, Spanish and Persian (Farsi) on every admin screen, every employee portal screen and both sign-in pages.
- A company default, chosen at install and changeable in Settings.
- A personal choice for each admin and employee, which follows them to any device.
- Persian reads right to left and shows Persian dates.
- Adding another language means adding one file and one entry in the language list.

## Not in this version

These stay in English: server error messages, the desktop chat app, alert messages, phone voice prompts, calendar invitation messages, log and audit entries, and the vendor-side support pages.

Also not included: automatic translation, editing translations in the UI, and a Persian (Jalali) calendar grid or date picker.

It would be a failure if English behaviour changed, if anything needed internet access, or if a Persian screen were only translated and not mirrored.

## Constraints

- The product runs on a customer's office network, so translations and fonts are bundled.
- Existing installs stay in English after upgrading.

## Approaches

| Approach | Trade-off |
|---|---|
| **vue-i18n** (chosen) | One new dependency. Plurals, filling in values and English fallback are already solved. |
| Own translation helper | No dependency, but we build and maintain the above ourselves. |
| Automatic translation while running | Needs internet and reads poorly. Ruled out. |

## Design

### Choosing the language

A person's own choice wins, then the company default, then English.

- **Install:** [install.sh](../../../install.sh) asks for the default language and writes `DEFAULT_LANGUAGE` to `.env`. Both compose files pass it to the backend.
- **Stored default:** `platform_settings.language`, empty until an admin saves one. While empty, `DEFAULT_LANGUAGE` applies.
- **Settings:** a "Company language" field beside Name and Theme.
- **Personal choice:** admins set it in Settings under their account, employees on the portal Account page. The first option is "Company default". Changing it applies at once, without a reload.
- **Storage:** a `user_languages` table keyed by account kind (admin or employee) and name. Deleting a user deletes the row, so a reused username starts clean.
- **Sign-in pages:** they use the language last used in that browser, otherwise the company default. They get no picker of their own.

### API

- `GET /api/theme` (public) also returns the company language.
- `GET /api/auth/me` and `GET /api/portal/me` also return the personal choice.
- `PUT /api/auth/me/language` and `PUT /api/portal/me/language` set it.
- `POST /api/settings` takes an optional `language`.
- Unsupported language codes are rejected.

### Translations

- `frontend/src/locales/{en,fr,es,fa}.json`, grouped by screen. English is the source and the fallback. Only the active language and English are loaded.
- Module names, descriptions and setup field labels come from module manifests. The frontend translates them by module id and falls back to the manifest's text.
- Server error messages are shown as sent, with their own text direction so they read correctly on a Persian screen.

### Persian and right to left

- The page direction follows the language. Left/right spacing and alignment in the styles become start/end. Arrows and other directional icons mirror.
- Text people typed (messages, names, wiki pages, file names) takes its direction from its content.
- Addresses, domains, IPs, extensions, passwords and code stay left to right with Latin digits.
- Vazirmatn is bundled as the Persian font.
- Displayed dates use the Persian calendar, and dates and counts use Persian digits.
- The calendar screen is translated and mirrored but keeps a Gregorian grid, with its titles forced to Gregorian so they match.
- Date entry fields are the browser's own and stay as the browser shows them.

## Testing

- Every language file has the same keys as English, with the same placeholders.
- Backend tests for the order of precedence, rejected codes and deletion with the user.
- Existing tests keep passing with English as the default.
- Browser tests: switch language, and check a Persian page is right to left.
- A visual pass over every screen in Persian, and in French for text that no longer fits.

## Calls made while writing this

- Sign-in pages have no language picker.
- Persian uses Persian digits for dates and counts.
- Translations are written by Claude. A native speaker should check them before a customer sees them.

## Left to the builder

Key names, how screens are split into translation groups, and the order in which screens are converted.
