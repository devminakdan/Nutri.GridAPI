-- +goose Up
-- Goose runs this migration in one transaction. Prevent writes during backfill.
LOCK TABLE workout_logs IN SHARE ROW EXCLUSIVE MODE;
CREATE TABLE muscle_groups (
 id TEXT PRIMARY KEY,
 name TEXT NOT NULL,
 emoji TEXT NOT NULL,
 sort_order INTEGER NOT NULL
);
INSERT INTO muscle_groups(id,name,emoji,sort_order) VALUES
('chest','Грудь','🏋️',10),
('back','Спина','🧗',20),
('legs','Ноги','🦵',30),
('shoulders','Плечи','🙋',40),
('arms','Руки','💪',50),
('core','Кор','🧘',60),
('full_body','Всё тело','🤸',70),
('cardio','Кардио','🏃',80);
CREATE TABLE workout_muscle_groups (
 user_id UUID NOT NULL,
 workout_local_id BIGINT NOT NULL,
 muscle_group_id TEXT NOT NULL REFERENCES muscle_groups(id) ON DELETE RESTRICT,
 PRIMARY KEY(user_id,workout_local_id,muscle_group_id),
 FOREIGN KEY(user_id,workout_local_id) REFERENCES workout_logs(user_id,local_id) ON DELETE CASCADE
);
CREATE INDEX workout_muscle_groups_user_group_idx ON workout_muscle_groups(user_id,muscle_group_id,workout_local_id);

-- Do not modify historical JSONB or timestamps. Malformed legacy data is skipped.
WITH exercise_groups AS (
 SELECT w.user_id,w.local_id,e,
 lower(btrim(e->>'muscle_group',chr(9) || chr(10) || chr(11) || chr(12) || chr(13) || chr(32) || chr(133) || chr(160) || chr(5760) || chr(8192) || chr(8193) || chr(8194) || chr(8195) || chr(8196) || chr(8197) || chr(8198) || chr(8199) || chr(8200) || chr(8201) || chr(8202) || chr(8232) || chr(8233) || chr(8239) || chr(8287) || chr(12288))) AS legacy
 FROM workout_logs w CROSS JOIN LATERAL jsonb_array_elements(
 CASE WHEN jsonb_typeof(w.exercises)='array' THEN w.exercises ELSE '[]'::jsonb END) e
 WHERE jsonb_typeof(e)='object'
)
INSERT INTO workout_muscle_groups(user_id,workout_local_id,muscle_group_id)
SELECT DISTINCT x.user_id,x.local_id,g.id
FROM exercise_groups x JOIN muscle_groups g ON
 CASE WHEN x.e ? 'muscle_group_id' AND x.e->'muscle_group_id' <> 'null'::jsonb
 THEN jsonb_typeof(x.e->'muscle_group_id')='string' AND x.e->>'muscle_group_id'=g.id
 ELSE jsonb_typeof(x.e->'muscle_group')='string' AND
 (x.legacy=g.id OR x.legacy=lower(g.name) OR (g.id='core' AND x.legacy='пресс') OR (g.id='full_body' AND x.legacy IN ('все тело','full body')))
 END;

-- +goose Down
DROP TABLE workout_muscle_groups;
DROP TABLE muscle_groups;
