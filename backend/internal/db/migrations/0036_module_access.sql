-- Which modules a group may NOT use. Only unticked boxes are stored, so an
-- install that never touches this behaves as before.
CREATE TABLE module_access_off (
    group_name TEXT NOT NULL,
    module_id  TEXT NOT NULL,
    PRIMARY KEY (group_name, module_id)
);
