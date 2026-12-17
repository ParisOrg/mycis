-- name: CreateControlRecordsForAssessment :exec
INSERT INTO control_records (assessment_id, framework_item_id)
SELECT sqlc.arg(assessment_id)::uuid, fi.id
FROM framework_items fi
JOIN framework_groups fg ON fg.id = fi.framework_group_id
WHERE fi.framework_id = sqlc.arg(framework_id)::uuid
  AND fi.is_active
  AND fg.is_active;

-- name: CopyControlRecordsFromPreviousAssessment :exec
INSERT INTO control_records (
  assessment_id,
  framework_item_id,
  owner_user_id,
  reviewer_user_id
)
SELECT
  sqlc.arg(assessment_id)::uuid,
  fi.id,
  cr.owner_user_id,
  cr.reviewer_user_id
FROM assessments a
JOIN framework_items fi ON fi.framework_id = a.framework_id
JOIN framework_groups fg ON fg.id = fi.framework_group_id
LEFT JOIN assessment_items ai ON ai.assessment_id = sqlc.arg(previous_assessment_id)::uuid
  AND ai.framework_item_id = fi.id
LEFT JOIN control_records cr ON cr.id = ai.control_record_id
WHERE a.id = sqlc.arg(previous_assessment_id)::uuid
  AND fi.is_active
  AND fg.is_active;

-- name: UpdateControlRecordOwner :exec
UPDATE control_records
SET owner_user_id = $2,
    updated_at = NOW()
WHERE id = $1;

-- name: UpdateControlRecordReviewer :exec
UPDATE control_records
SET reviewer_user_id = $2,
    updated_at = NOW()
WHERE id = $1;

-- name: UpdateControlRecordNotes :exec
UPDATE control_records
SET notes = $2,
    is_not_applicable = $3,
    updated_at = NOW()
WHERE id = $1;

-- name: BulkAssignControlRecordOwner :many
WITH updated_controls AS (
  UPDATE control_records cr
  SET owner_user_id = sqlc.arg(owner_user_id),
      updated_at = NOW()
  FROM assessment_items ai
  WHERE ai.control_record_id = cr.id
    AND ai.assessment_id = sqlc.arg(assessment_id)::uuid
    AND ai.id = ANY(sqlc.arg(item_ids)::uuid[])
  RETURNING ai.id
),
touched_items AS (
  UPDATE assessment_items ai
  SET updated_by = sqlc.arg(updated_by),
      updated_at = NOW()
  FROM updated_controls uc
  WHERE ai.id = uc.id
  RETURNING ai.id
)
SELECT id FROM touched_items;

-- name: BulkAssignControlRecordReviewer :many
WITH updated_controls AS (
  UPDATE control_records cr
  SET reviewer_user_id = sqlc.arg(reviewer_user_id),
      updated_at = NOW()
  FROM assessment_items ai
  WHERE ai.control_record_id = cr.id
    AND ai.assessment_id = sqlc.arg(assessment_id)::uuid
    AND ai.id = ANY(sqlc.arg(item_ids)::uuid[])
  RETURNING ai.id
),
touched_items AS (
  UPDATE assessment_items ai
  SET updated_by = sqlc.arg(updated_by),
      updated_at = NOW()
  FROM updated_controls uc
  WHERE ai.id = uc.id
  RETURNING ai.id
)
SELECT id FROM touched_items;
