-- The server's own bot, which tells people about things by message.

ALTER TABLE users
    -- What a bot of the server does. Nobody can change it, sign in as it, or put it anywhere.
    ADD COLUMN server_bot text UNIQUE CHECK (server_bot = 'notices'),
    ADD CHECK (server_bot IS NULL OR active AND bot_type IS NOT NULL AND bot_owner_id IS NULL AND password_hash = '');
INSERT INTO users (email, display_name, password_hash, role, bot_type, email_visibility, server_bot)
VALUES ('notification-bot@whisperwell.invalid', 'Notification Bot', '', 400, 1, 1, 'notices');

-- As before, without the server's own bot: it has no role, so it is nobody's colleague.
CREATE OR REPLACE VIEW group_people AS
    SELECT m.group_id, m.user_id FROM group_members m JOIN users u USING (user_id) WHERE u.active
    UNION ALL
    SELECT g.group_id, u.user_id FROM users u JOIN groups g ON g.system AND g.name = ANY(CASE u.role
        WHEN 100 THEN '{role:owners}'::text[] WHEN 200 THEN '{role:administrators}' WHEN 300 THEN '{role:moderators}'
        WHEN 400 THEN '{role:members,role:fullmembers}' ELSE '{role:everyone}' END)
    WHERE u.active AND u.server_bot IS NULL;

ALTER TABLE invitations
    -- What the person who made it writes to whoever joins, or nothing.
    ADD COLUMN welcome text NOT NULL DEFAULT '' CHECK (length(welcome) <= 8000);
-- Zulip always tells about these. It was saved wrongly before anything read it.
UPDATE invitations SET notify = true WHERE several;
