-- Local test accounts. Never run against a shared or production database.
-- The 'dev:' apple_sub prefix cannot collide with real Apple subjects.
BEGIN;
INSERT INTO users (id, apple_sub, display_name, preferred_language) VALUES
    ('00000000-0000-7000-8000-000000000001', 'dev:stella', 'Stella', 'ko'),
    ('00000000-0000-7000-8000-000000000002', 'dev:yichen', 'Yichen', 'zh-Hans')
ON CONFLICT DO NOTHING;
INSERT INTO circles (id, name, created_by) VALUES
    ('00000000-0000-7000-8000-000000000010', 'Dev circle', '00000000-0000-7000-8000-000000000001')
ON CONFLICT DO NOTHING;
INSERT INTO circle_members (circle_id, user_id, role) VALUES
    ('00000000-0000-7000-8000-000000000010', '00000000-0000-7000-8000-000000000001', 'owner'),
    ('00000000-0000-7000-8000-000000000010', '00000000-0000-7000-8000-000000000002', 'member')
ON CONFLICT DO NOTHING;
COMMIT;
