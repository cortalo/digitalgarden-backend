-- Adds attachment tracking: which files each user has uploaded, and which
-- of those each note embeds. The bytes themselves live in Supabase
-- Storage (bucket "digitalgarden"), never here — see CLAUDE.md.
--
-- Run this against the already-migrated database (after 002); it's
-- incremental. db/schema.sql has the same tables for a fresh setup.

-- One row per file a user has uploaded via POST /api/attachments, keyed
-- by content hash: uploads are content-addressed, so the same bytes
-- uploaded twice by the same user are one row (and one stored object).
-- A row is written only after the object is stored, so a row existing
-- means the object exists — publish checks this table rather than
-- calling Storage.
create table if not exists digitalgarden.digitalgarden_attachment (
  user_id      bigint not null references digitalgarden.digitalgarden_user(user_id),
  sha256       text not null,
  content_type text not null,
  size         bigint not null,
  storage_path text not null,
  created_at   timestamptz not null default now(),
  primary key (user_id, sha256)
);

-- Which uploaded file each local image a note embeds resolves to, by the
-- file name the note's markdown uses (`![[x.png]]` -> 'x.png').
--
-- parsed_tree already has the resolved URLs baked in, so reads never
-- touch this table. It exists because raw_markdown alone doesn't say
-- which object 'x.png' meant: regenerating parsed_tree later (after a
-- parser change — see CLAUDE.md on the stale-cache problem) needs this
-- mapping, and so does editing a note without re-uploading its images.
--
-- Deleting a note drops its rows; the attachments themselves stay, since
-- another note may embed the same file.
create table if not exists digitalgarden.digitalgarden_note_attachment (
  note_id  bigint not null references digitalgarden.digitalgarden_note(note_id) on delete cascade,
  filename text not null,
  user_id  bigint not null,
  sha256   text not null,
  primary key (note_id, filename),
  foreign key (user_id, sha256) references digitalgarden.digitalgarden_attachment(user_id, sha256)
);
