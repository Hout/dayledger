CREATE TABLE entries (
                   id INTEGER PRIMARY KEY,
                   created_at TEXT NOT NULL,
                   tz TEXT NOT NULL,
                   local_date TEXT NOT NULL,
                   body TEXT NOT NULL CHECK (length(trim(body)) > 0)
               );
               CREATE TABLE entry_tags (
                   entry_id INTEGER NOT NULL REFERENCES entries(id) ON DELETE CASCADE,
                   tag TEXT NOT NULL,
                   PRIMARY KEY (entry_id, tag)
               );
               CREATE TABLE todos (
                   id TEXT PRIMARY KEY,
                   entry_id INTEGER NOT NULL REFERENCES entries(id) ON DELETE CASCADE,
                   ordinal INTEGER NOT NULL CHECK (ordinal > 0),
                   text TEXT NOT NULL,
                   status TEXT NOT NULL CHECK (status IN ('open','done','cancelled')),
                   due TEXT,
                   priority TEXT NOT NULL CHECK (priority IN ('low','normal','high')),
                   created_at TEXT NOT NULL,
                   UNIQUE (entry_id, ordinal)
               );
               CREATE TABLE todo_tags (
                   todo_id TEXT NOT NULL REFERENCES todos(id) ON DELETE CASCADE,
                   tag TEXT NOT NULL,
                   PRIMARY KEY (todo_id, tag)
               );
               CREATE TABLE todo_events (
                   id INTEGER PRIMARY KEY,
                   todo_id TEXT NOT NULL REFERENCES todos(id) ON DELETE RESTRICT,
                   at TEXT NOT NULL,
                   action TEXT NOT NULL CHECK (
                       action IN ('created','status','due','priority','note','text')
                   ),
                   old_value TEXT,
                   new_value TEXT,
                   note TEXT
               );
               INSERT INTO entries VALUES (1, '2026-12-28T08:15:00Z', 'Europe/Amsterdam',
                                          '2026-12-28', 'Legacy #old\nTODO[261228-1]: Legacy todo');
               INSERT INTO entry_tags VALUES (1, 'old');
               INSERT INTO todos VALUES ('261228-1', 1, 1, 'Legacy todo', 'open',
                                         '2026-12-30', 'normal', '2026-12-28T08:15:00Z');
               INSERT INTO todo_tags VALUES ('261228-1', 'legacy');
               INSERT INTO todo_events VALUES (1, '261228-1', '2026-12-28T08:15:00Z',
                   'created', NULL, 'status=open due=2026-12-30 priority=normal', NULL);
               PRAGMA user_version = 1;
