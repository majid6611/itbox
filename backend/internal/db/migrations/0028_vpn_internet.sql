-- When on, devices on the VPN send ALL their internet traffic through this
-- server (so websites see the server's address, not the person's own).
ALTER TABLE platform_settings ADD COLUMN vpn_internet BOOLEAN NOT NULL DEFAULT false;
