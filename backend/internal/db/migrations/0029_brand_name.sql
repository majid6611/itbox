-- The name shown in the header, on the login screens and in the browser tab.
-- Empty = the default, "IT Platform". An admin sets their company or product name.
ALTER TABLE platform_settings ADD COLUMN brand_name TEXT NOT NULL DEFAULT '';
