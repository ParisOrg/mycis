package service

import (
	"errors"
	"fmt"
	"slices"
	"testing"
	"time"

	"github.com/google/uuid"

	"mycis/internal/db"
)

func TestAssessmentControlRecordsRemainIsolatedAcrossAssessmentsAndCycles(t *testing.T) {
	h := newIntegrationHarness(t)

	if err := h.services.Frameworks.SeedFramework(h.ctx, "cis-v8-1", false); err != nil {
		t.Fatal(err)
	}

	admin := h.createAdmin(t)
	owner := h.createUser(t, "Owner", "owner@example.com", db.UserRoleEditor)
	reviewer := h.createUser(t, "Reviewer", "reviewer@example.com", db.UserRoleEditor)
	framework := h.onlyFramework(t)

	startDate := time.Date(2026, time.April, 1, 0, 0, 0, 0, time.UTC)
	dueDate := time.Date(2026, time.April, 30, 0, 0, 0, 0, time.UTC)

	assessmentOne, err := h.services.Assessments.CreateAssessment(h.ctx, admin, CreateAssessmentInput{
		FrameworkID: framework.ID,
		Name:        "Assessment One",
		Scope:       "Production",
		StartDate:   startDate,
		DueDate:     dueDate,
	})
	if err != nil {
		t.Fatal(err)
	}

	itemsOne, err := h.services.Assessments.ListAssessmentItems(h.ctx, assessmentOne.ID.String(), AssessmentItemFilters{})
	if err != nil {
		t.Fatal(err)
	}
	if len(itemsOne) == 0 {
		t.Fatal("expected seeded assessment items")
	}

	sourceItem := itemsOne[0]
	notes := "Documented as not applicable in the original assessment"
	if err := h.services.Items.Update(h.ctx, admin, UpdateItemInput{
		ID:             sourceItem.ID,
		OwnerUserID:    &owner.ID,
		ReviewerUserID: &reviewer.ID,
		Status:         db.AssessmentItemStatusNotApplicable,
		Priority:       sourceItem.Priority,
		DueDate:        sourceItem.DueDate,
		Notes:          &notes,
	}); err != nil {
		t.Fatal(err)
	}

	if err := h.services.Items.AddComment(h.ctx, owner, sourceItem.ID.String(), "Owner note"); err != nil {
		t.Fatal(err)
	}
	if err := h.services.Items.AddEvidenceLink(h.ctx, owner, sourceItem.ID.String(), "Evidence", "https://example.com/evidence"); err != nil {
		t.Fatal(err)
	}

	assessmentTwo, err := h.services.Assessments.CreateAssessment(h.ctx, admin, CreateAssessmentInput{
		FrameworkID: framework.ID,
		Name:        "Assessment Two",
		Scope:       "Production",
		StartDate:   startDate.AddDate(0, 1, 0),
		DueDate:     dueDate.AddDate(0, 1, 0),
	})
	if err != nil {
		t.Fatal(err)
	}

	itemsTwo, err := h.services.Assessments.ListAssessmentItems(h.ctx, assessmentTwo.ID.String(), AssessmentItemFilters{})
	if err != nil {
		t.Fatal(err)
	}
	secondItem := findAssessmentItem(t, itemsTwo, sourceItem.FrameworkItemID)
	if secondItem.OwnerUserID.Valid {
		t.Fatalf("expected owner to be reset, got %v", secondItem.OwnerUserID)
	}
	if secondItem.ReviewerUserID.Valid {
		t.Fatalf("expected reviewer to be reset, got %v", secondItem.ReviewerUserID)
	}
	if secondItem.Status != db.AssessmentItemStatusNotStarted {
		t.Fatalf("expected status reset to not_started, got %s", secondItem.Status)
	}

	secondDetail, err := h.services.Items.GetDetail(h.ctx, secondItem.ID.String())
	if err != nil {
		t.Fatal(err)
	}
	if secondDetail.Item.Notes != "" {
		t.Fatalf("expected notes to reset, got %q", secondDetail.Item.Notes)
	}
	if len(secondDetail.Comments) != 0 {
		t.Fatalf("expected no comments on new assessment, got %d", len(secondDetail.Comments))
	}
	if len(secondDetail.Evidence) != 0 {
		t.Fatalf("expected no evidence on new assessment, got %d", len(secondDetail.Evidence))
	}

	cycle, err := h.services.Assessments.CreateCycleFromPrevious(h.ctx, admin, CreateCycleInput{
		PreviousAssessmentID: assessmentOne.ID,
		Name:                 "Assessment One Cycle 2",
		Scope:                "Production",
		StartDate:            startDate.AddDate(0, 2, 0),
		DueDate:              dueDate.AddDate(0, 2, 0),
	})
	if err != nil {
		t.Fatal(err)
	}

	cycleItems, err := h.services.Assessments.ListAssessmentItems(h.ctx, cycle.ID.String(), AssessmentItemFilters{})
	if err != nil {
		t.Fatal(err)
	}
	cycleItem := findAssessmentItem(t, cycleItems, sourceItem.FrameworkItemID)
	if !cycleItem.OwnerUserID.Valid || cycleItem.OwnerUserID.Bytes != owner.ID {
		t.Fatalf("expected owner to carry forward, got %v", cycleItem.OwnerUserID)
	}
	if !cycleItem.ReviewerUserID.Valid || cycleItem.ReviewerUserID.Bytes != reviewer.ID {
		t.Fatalf("expected reviewer to carry forward, got %v", cycleItem.ReviewerUserID)
	}
	if cycleItem.Status != db.AssessmentItemStatusNotStarted {
		t.Fatalf("expected cycle status reset to not_started, got %s", cycleItem.Status)
	}

	cycleDetail, err := h.services.Items.GetDetail(h.ctx, cycleItem.ID.String())
	if err != nil {
		t.Fatal(err)
	}
	if cycleDetail.Item.Notes != "" {
		t.Fatalf("expected cycle notes to reset, got %q", cycleDetail.Item.Notes)
	}
	if cycleDetail.Item.IsNotApplicable {
		t.Fatal("expected cycle not_applicable flag to reset")
	}
	if len(cycleDetail.Comments) != 0 {
		t.Fatalf("expected no cycle comments, got %d", len(cycleDetail.Comments))
	}
	if len(cycleDetail.Evidence) != 0 {
		t.Fatalf("expected no cycle evidence, got %d", len(cycleDetail.Evidence))
	}

	sourceDetail, err := h.services.Items.GetDetail(h.ctx, sourceItem.ID.String())
	if err != nil {
		t.Fatal(err)
	}
	if !sourceDetail.Item.IsNotApplicable {
		t.Fatal("expected original assessment to remain not applicable")
	}
	if len(sourceDetail.Comments) != 1 {
		t.Fatalf("expected original assessment comments to remain, got %d", len(sourceDetail.Comments))
	}
	if len(sourceDetail.Evidence) != 1 {
		t.Fatalf("expected original assessment evidence to remain, got %d", len(sourceDetail.Evidence))
	}
}

func TestForceReseedUsesOnlyActiveFrameworkRowsForNewAssessmentsAndCycles(t *testing.T) {
	h := newIntegrationHarness(t)

	slug := fmt.Sprintf("force-reseed-%d", time.Now().UnixNano())
	h.writeFrameworkSeed(t, slug, testFrameworkSeedYAML(slug, "1.0.0", "1.1"))
	if err := h.services.Frameworks.SeedFramework(h.ctx, slug, false); err != nil {
		t.Fatal(err)
	}

	admin := h.createAdmin(t)
	framework := h.onlyFramework(t)

	startDate := time.Date(2026, time.April, 1, 0, 0, 0, 0, time.UTC)
	dueDate := time.Date(2026, time.April, 30, 0, 0, 0, 0, time.UTC)

	originalAssessment, err := h.services.Assessments.CreateAssessment(h.ctx, admin, CreateAssessmentInput{
		FrameworkID: framework.ID,
		Name:        "Original Assessment",
		Scope:       "Production",
		StartDate:   startDate,
		DueDate:     dueDate,
	})
	if err != nil {
		t.Fatal(err)
	}

	originalItems, err := h.services.Assessments.ListAssessmentItems(h.ctx, originalAssessment.ID.String(), AssessmentItemFilters{})
	if err != nil {
		t.Fatal(err)
	}
	if codes := assessmentItemCodes(originalItems); len(codes) != 1 || codes[0] != "1.1" {
		t.Fatalf("expected original assessment to contain [1.1], got %v", codes)
	}

	h.writeFrameworkSeed(t, slug, testFrameworkSeedYAML(slug, "1.0.0", "1.2"))
	if err := h.services.Frameworks.SeedFramework(h.ctx, slug, true); err != nil {
		t.Fatal(err)
	}

	reseededAssessment, err := h.services.Assessments.CreateAssessment(h.ctx, admin, CreateAssessmentInput{
		FrameworkID: framework.ID,
		Name:        "Reseeded Assessment",
		Scope:       "Production",
		StartDate:   startDate.AddDate(0, 1, 0),
		DueDate:     dueDate.AddDate(0, 1, 0),
	})
	if err != nil {
		t.Fatal(err)
	}

	reseededItems, err := h.services.Assessments.ListAssessmentItems(h.ctx, reseededAssessment.ID.String(), AssessmentItemFilters{})
	if err != nil {
		t.Fatal(err)
	}
	if codes := assessmentItemCodes(reseededItems); len(codes) != 1 || codes[0] != "1.2" {
		t.Fatalf("expected new assessment to contain only active item [1.2], got %v", codes)
	}

	cycle, err := h.services.Assessments.CreateCycleFromPrevious(h.ctx, admin, CreateCycleInput{
		PreviousAssessmentID: originalAssessment.ID,
		Name:                 "Cycle After Reseed",
		Scope:                "Production",
		StartDate:            startDate.AddDate(0, 2, 0),
		DueDate:              dueDate.AddDate(0, 2, 0),
	})
	if err != nil {
		t.Fatal(err)
	}

	cycleItems, err := h.services.Assessments.ListAssessmentItems(h.ctx, cycle.ID.String(), AssessmentItemFilters{})
	if err != nil {
		t.Fatal(err)
	}
	if codes := assessmentItemCodes(cycleItems); len(codes) != 1 || codes[0] != "1.2" {
		t.Fatalf("expected cycle to contain only active item [1.2], got %v", codes)
	}

	originalItemsAfterReseed, err := h.services.Assessments.ListAssessmentItems(h.ctx, originalAssessment.ID.String(), AssessmentItemFilters{})
	if err != nil {
		t.Fatal(err)
	}
	if codes := assessmentItemCodes(originalItemsAfterReseed); len(codes) != 1 || codes[0] != "1.1" {
		t.Fatalf("expected historical assessment to keep [1.1], got %v", codes)
	}
}

func TestSeedFrameworkPreservesYamlOrderForNonNumericCodes(t *testing.T) {
	h := newIntegrationHarness(t)

	slug := fmt.Sprintf("ordered-%d", time.Now().UnixNano())
	h.writeFrameworkSeed(t, slug, testOrderedFrameworkSeedYAML(slug))
	if err := h.services.Frameworks.SeedFramework(h.ctx, slug, false); err != nil {
		t.Fatal(err)
	}

	admin := h.createAdmin(t)
	framework := h.onlyFramework(t)

	groups, err := h.services.Frameworks.ListGroupsByFramework(h.ctx, framework.ID.String())
	if err != nil {
		t.Fatal(err)
	}
	groupCodes := make([]string, 0, len(groups))
	for _, group := range groups {
		groupCodes = append(groupCodes, group.Code)
	}
	if want := []string{"ZZ", "AA", "MM"}; !slices.Equal(groupCodes, want) {
		t.Fatalf("unexpected group order: got %v want %v", groupCodes, want)
	}

	assessment, err := h.services.Assessments.CreateAssessment(h.ctx, admin, CreateAssessmentInput{
		FrameworkID: framework.ID,
		Name:        "Ordered Assessment",
		Scope:       "Production",
		StartDate:   time.Date(2026, time.April, 1, 0, 0, 0, 0, time.UTC),
		DueDate:     time.Date(2026, time.April, 30, 0, 0, 0, 0, time.UTC),
	})
	if err != nil {
		t.Fatal(err)
	}

	items, err := h.services.Assessments.ListAssessmentItems(h.ctx, assessment.ID.String(), AssessmentItemFilters{})
	if err != nil {
		t.Fatal(err)
	}
	if got, want := assessmentItemCodes(items), []string{"ZZ-two", "AA-one", "MM-three", "AA-nine"}; !slices.Equal(got, want) {
		t.Fatalf("unexpected assessment item order: got %v want %v", got, want)
	}
}

func TestNISTCSF20SeedUsesOnlyActiveCoreItems(t *testing.T) {
	h := newIntegrationHarness(t)

	if err := h.services.Frameworks.SeedFramework(h.ctx, "nist-csf-2-0", false); err != nil {
		t.Fatal(err)
	}

	admin := h.createAdmin(t)
	framework := h.onlyFramework(t)

	assessment, err := h.services.Assessments.CreateAssessment(h.ctx, admin, CreateAssessmentInput{
		FrameworkID: framework.ID,
		Name:        "NIST Assessment",
		Scope:       "Production",
		StartDate:   time.Date(2026, time.April, 1, 0, 0, 0, 0, time.UTC),
		DueDate:     time.Date(2026, time.April, 30, 0, 0, 0, 0, time.UTC),
	})
	if err != nil {
		t.Fatal(err)
	}

	items, err := h.services.Assessments.ListAssessmentItems(h.ctx, assessment.ID.String(), AssessmentItemFilters{})
	if err != nil {
		t.Fatal(err)
	}
	if got := len(items); got != 106 {
		t.Fatalf("expected 106 active NIST CSF 2.0 items, got %d", got)
	}

	codes := assessmentItemCodes(items)
	for _, withdrawn := range []string{
		"PR.DS-03",
		"PR.DS-04",
		"PR.DS-05",
		"PR.DS-12",
		"DE.CM-04",
		"DE.CM-05",
		"DE.CM-07",
		"DE.CM-08",
		"DE.AE-01",
		"DE.AE-05",
		"RS.AN-01",
		"RS.AN-02",
		"RS.AN-04",
		"RS.AN-05",
		"RS.CO-01",
		"RC.CO-01",
		"RC.CO-02",
	} {
		if slices.Contains(codes, withdrawn) {
			t.Fatalf("expected withdrawn item %s to be absent from new assessments", withdrawn)
		}
	}

	for _, active := range []string{"GV.OC-01", "PR.IR-04", "RS.CO-02", "RC.CO-04"} {
		if !slices.Contains(codes, active) {
			t.Fatalf("expected active item %s to be present", active)
		}
	}
}

func TestRepairFrameworkItemReferencesRebindsOnlySafeAssessments(t *testing.T) {
	h := newIntegrationHarness(t)

	admin := h.createAdmin(t)

	framework, err := h.queries.CreateFramework(h.ctx, db.CreateFrameworkParams{
		Slug:    "repair-framework",
		Label:   "Repair Framework",
		Version: "1.0.0",
		Status:  "active",
	})
	if err != nil {
		t.Fatal(err)
	}

	group, err := h.queries.UpsertFrameworkGroup(h.ctx, db.UpsertFrameworkGroupParams{
		FrameworkID: framework.ID,
		Code:        "GRP",
		Title:       "Group",
		Summary:     "Group summary",
		Description: "Group description",
		SortOrder:   1,
	})
	if err != nil {
		t.Fatal(err)
	}

	legacyItem, err := h.queries.UpsertFrameworkItem(h.ctx, db.UpsertFrameworkItemParams{
		FrameworkID:      framework.ID,
		FrameworkGroupID: group.ID,
		Code:             "LEGACY-01",
		Title:            "Legacy item",
		Summary:          "Legacy item",
		Description:      "Legacy item",
		SortOrder:        1,
		AssetClass:       "Systems",
		SecurityFunction: "RESPOND",
		Tags:             []string{"legacy"},
	})
	if err != nil {
		t.Fatal(err)
	}

	safeAssessment, err := h.services.Assessments.CreateAssessment(h.ctx, admin, CreateAssessmentInput{
		FrameworkID: framework.ID,
		Name:        "Safe Assessment",
		Scope:       "Production",
		StartDate:   time.Date(2026, time.April, 1, 0, 0, 0, 0, time.UTC),
		DueDate:     time.Date(2026, time.April, 30, 0, 0, 0, 0, time.UTC),
	})
	if err != nil {
		t.Fatal(err)
	}

	canonicalItem, err := h.queries.UpsertFrameworkItem(h.ctx, db.UpsertFrameworkItemParams{
		FrameworkID:      framework.ID,
		FrameworkGroupID: group.ID,
		Code:             "CANONICAL-01",
		Title:            "Canonical item",
		Summary:          "Canonical item",
		Description:      "Canonical item",
		SortOrder:        2,
		AssetClass:       "Systems",
		SecurityFunction: "RESPOND",
		Tags:             []string{"canonical"},
	})
	if err != nil {
		t.Fatal(err)
	}

	conflictingAssessment, err := h.services.Assessments.CreateAssessment(h.ctx, admin, CreateAssessmentInput{
		FrameworkID: framework.ID,
		Name:        "Conflicting Assessment",
		Scope:       "Production",
		StartDate:   time.Date(2026, time.May, 1, 0, 0, 0, 0, time.UTC),
		DueDate:     time.Date(2026, time.May, 31, 0, 0, 0, 0, time.UTC),
	})
	if err != nil {
		t.Fatal(err)
	}

	if err := repairFrameworkItemReferences(h.ctx, h.queries, framework.ID, []frameworkItemRepairRule{
		{
			LegacyCode:    "LEGACY-01",
			CanonicalCode: "CANONICAL-01",
		},
	}); err != nil {
		t.Fatal(err)
	}

	safeItems, err := h.services.Assessments.ListAssessmentItems(h.ctx, safeAssessment.ID.String(), AssessmentItemFilters{})
	if err != nil {
		t.Fatal(err)
	}
	if got := assessmentItemCodes(safeItems); len(got) != 1 || got[0] != "CANONICAL-01" {
		t.Fatalf("expected safe assessment to rebind to CANONICAL-01, got %v", got)
	}
	var safeControlFrameworkItemID string
	if err := h.pool.QueryRow(h.ctx, `
		SELECT cr.framework_item_id::text
		FROM control_records cr
		JOIN assessment_items ai ON ai.control_record_id = cr.id
		WHERE ai.id = $1
	`, safeItems[0].ID).Scan(&safeControlFrameworkItemID); err != nil {
		t.Fatal(err)
	}
	if safeControlFrameworkItemID != canonicalItem.ID.String() {
		t.Fatalf("expected safe control record to point at canonical item, got %s want %s", safeControlFrameworkItemID, canonicalItem.ID)
	}

	conflictingItems, err := h.services.Assessments.ListAssessmentItems(h.ctx, conflictingAssessment.ID.String(), AssessmentItemFilters{})
	if err != nil {
		t.Fatal(err)
	}
	if got := assessmentItemCodes(conflictingItems); !slices.Equal(got, []string{"LEGACY-01", "CANONICAL-01"}) {
		t.Fatalf("expected conflicting assessment to keep both items, got %v", got)
	}
	conflictingLegacyItem := findAssessmentItemByCode(t, conflictingItems, "LEGACY-01")
	var conflictingControlFrameworkItemID string
	if err := h.pool.QueryRow(h.ctx, `
		SELECT cr.framework_item_id::text
		FROM control_records cr
		JOIN assessment_items ai ON ai.control_record_id = cr.id
		WHERE ai.id = $1
	`, conflictingLegacyItem.ID).Scan(&conflictingControlFrameworkItemID); err != nil {
		t.Fatal(err)
	}
	if conflictingControlFrameworkItemID != legacyItem.ID.String() {
		t.Fatalf("expected conflicting legacy control record to stay on legacy item, got %s want %s", conflictingControlFrameworkItemID, legacyItem.ID)
	}
}

func TestUpdateClearsNotesAndNotApplicableFlag(t *testing.T) {
	h := newIntegrationHarness(t)

	if err := h.services.Frameworks.SeedFramework(h.ctx, "cis-v8-1", false); err != nil {
		t.Fatal(err)
	}

	admin := h.createAdmin(t)
	framework := h.onlyFramework(t)

	assessment, err := h.services.Assessments.CreateAssessment(h.ctx, admin, CreateAssessmentInput{
		FrameworkID: framework.ID,
		Name:        "Assessment",
		Scope:       "Production",
		StartDate:   time.Date(2026, time.April, 1, 0, 0, 0, 0, time.UTC),
		DueDate:     time.Date(2026, time.April, 30, 0, 0, 0, 0, time.UTC),
	})
	if err != nil {
		t.Fatal(err)
	}

	items, err := h.services.Assessments.ListAssessmentItems(h.ctx, assessment.ID.String(), AssessmentItemFilters{})
	if err != nil {
		t.Fatal(err)
	}
	if len(items) == 0 {
		t.Fatal("expected seeded assessment items")
	}

	item := items[0]
	notes := "Legacy note"
	if err := h.services.Items.Update(h.ctx, admin, UpdateItemInput{
		ID:       item.ID,
		Status:   db.AssessmentItemStatusNotApplicable,
		Priority: item.Priority,
		DueDate:  item.DueDate,
		Notes:    &notes,
	}); err != nil {
		t.Fatal(err)
	}

	if err := h.services.Items.Update(h.ctx, admin, UpdateItemInput{
		ID:       item.ID,
		Status:   db.AssessmentItemStatusInProgress,
		Priority: item.Priority,
		DueDate:  item.DueDate,
	}); err != nil {
		t.Fatal(err)
	}

	detail, err := h.services.Items.GetDetail(h.ctx, item.ID.String())
	if err != nil {
		t.Fatal(err)
	}
	if detail.Item.IsNotApplicable {
		t.Fatal("expected not-applicable flag to be cleared")
	}
	if detail.Item.Notes != "" {
		t.Fatalf("expected notes to be cleared, got %q", detail.Item.Notes)
	}
}

func TestListAssessmentItemsUnassignedFilterReturnsOnlyOpenOwnerlessItems(t *testing.T) {
	h := newIntegrationHarness(t)

	slug := fmt.Sprintf("assessment-unassigned-%d", time.Now().UnixNano())
	h.writeFrameworkSeed(t, slug, testOrderedFrameworkSeedYAML(slug))
	if err := h.services.Frameworks.SeedFramework(h.ctx, slug, false); err != nil {
		t.Fatal(err)
	}

	admin := h.createAdmin(t)
	owner := h.createUser(t, "Owner", "owner@example.com", db.UserRoleEditor)
	framework := h.onlyFramework(t)

	assessment, err := h.services.Assessments.CreateAssessment(h.ctx, admin, CreateAssessmentInput{
		FrameworkID: framework.ID,
		Name:        "Assessment Filters",
		Scope:       "Production",
		StartDate:   time.Date(2026, time.April, 1, 0, 0, 0, 0, time.UTC),
		DueDate:     time.Date(2026, time.April, 30, 0, 0, 0, 0, time.UTC),
	})
	if err != nil {
		t.Fatal(err)
	}

	items, err := h.services.Assessments.ListAssessmentItems(h.ctx, assessment.ID.String(), AssessmentItemFilters{})
	if err != nil {
		t.Fatal(err)
	}

	unassignedInProgress := findAssessmentItemByCode(t, items, "ZZ-two")
	if err := h.services.Items.Update(h.ctx, admin, UpdateItemInput{
		ID:       unassignedInProgress.ID,
		Status:   db.AssessmentItemStatusInProgress,
		Priority: unassignedInProgress.Priority,
		DueDate:  unassignedInProgress.DueDate,
	}); err != nil {
		t.Fatal(err)
	}

	blockedReason := "Waiting on evidence"
	assignedBlocked := findAssessmentItemByCode(t, items, "AA-one")
	if err := h.services.Items.Update(h.ctx, admin, UpdateItemInput{
		ID:            assignedBlocked.ID,
		OwnerUserID:   &owner.ID,
		Status:        db.AssessmentItemStatusBlocked,
		Priority:      assignedBlocked.Priority,
		DueDate:       assignedBlocked.DueDate,
		BlockedReason: &blockedReason,
	}); err != nil {
		t.Fatal(err)
	}

	completedUnassigned := findAssessmentItemByCode(t, items, "MM-three")
	score := int32(4)
	if err := h.services.Items.Update(h.ctx, admin, UpdateItemInput{
		ID:       completedUnassigned.ID,
		Status:   db.AssessmentItemStatusValidated,
		Score:    &score,
		Priority: completedUnassigned.Priority,
		DueDate:  completedUnassigned.DueDate,
	}); err != nil {
		t.Fatal(err)
	}

	secondBlockedReason := "Waiting on vendor response"
	unassignedBlocked := findAssessmentItemByCode(t, items, "AA-nine")
	if err := h.services.Items.Update(h.ctx, admin, UpdateItemInput{
		ID:            unassignedBlocked.ID,
		Status:        db.AssessmentItemStatusBlocked,
		Priority:      unassignedBlocked.Priority,
		DueDate:       unassignedBlocked.DueDate,
		BlockedReason: &secondBlockedReason,
	}); err != nil {
		t.Fatal(err)
	}

	unassigned := true
	unassignedItems, err := h.services.Assessments.ListAssessmentItems(h.ctx, assessment.ID.String(), AssessmentItemFilters{
		Unassigned: &unassigned,
	})
	if err != nil {
		t.Fatal(err)
	}
	if got, want := assessmentItemCodes(unassignedItems), []string{"ZZ-two", "AA-nine"}; !slices.Equal(got, want) {
		t.Fatalf("unexpected unassigned item codes: got %v want %v", got, want)
	}

	groupCode := "AA"
	status := string(db.AssessmentItemStatusBlocked)
	composedItems, err := h.services.Assessments.ListAssessmentItems(h.ctx, assessment.ID.String(), AssessmentItemFilters{
		GroupCode:  &groupCode,
		Status:     &status,
		Unassigned: &unassigned,
	})
	if err != nil {
		t.Fatal(err)
	}
	if got, want := assessmentItemCodes(composedItems), []string{"AA-nine"}; !slices.Equal(got, want) {
		t.Fatalf("unexpected composed filter item codes: got %v want %v", got, want)
	}
}

func TestListAssessmentItemsFalseBoolFiltersReturnAllItems(t *testing.T) {
	h := newIntegrationHarness(t)

	slug := fmt.Sprintf("assessment-bool-%d", time.Now().UnixNano())
	h.writeFrameworkSeed(t, slug, testFrameworkSeedYAML(slug, "1.0.0", "1.1", "1.2"))
	if err := h.services.Frameworks.SeedFramework(h.ctx, slug, false); err != nil {
		t.Fatal(err)
	}

	admin := h.createAdmin(t)
	framework := h.onlyFramework(t)
	assessment, err := h.services.Assessments.CreateAssessment(h.ctx, admin, CreateAssessmentInput{
		FrameworkID: framework.ID,
		Name:        "Bool Filter Assessment",
		Scope:       "Production",
		StartDate:   time.Date(2026, time.April, 1, 0, 0, 0, 0, time.UTC),
		DueDate:     time.Date(2026, time.April, 30, 0, 0, 0, 0, time.UTC),
	})
	if err != nil {
		t.Fatal(err)
	}

	falseVal := false
	items, err := h.services.Assessments.ListAssessmentItems(h.ctx, assessment.ID.String(), AssessmentItemFilters{
		Unassigned: &falseVal,
		Overdue:    &falseVal,
	})
	if err != nil {
		t.Fatal(err)
	}
	if len(items) != 2 {
		t.Fatalf("expected all 2 items when bool filters are false, got %d", len(items))
	}
}

func TestBulkUpdateItemsAppliesAllActions(t *testing.T) {
	h := newIntegrationHarness(t)
	admin, assessment, items := seedSingleItemAssessment(t, h, "bulk-actions")
	owner := h.createUser(t, "Owner", "owner@example.com", db.UserRoleEditor)
	reviewer := h.createUser(t, "Reviewer", "reviewer@example.com", db.UserRoleEditor)

	newDue := time.Date(2026, time.May, 15, 0, 0, 0, 0, time.UTC)
	priority := db.ItemPriorityCritical
	itemIDs := []uuid.UUID{items[0].ID}

	for _, input := range []BulkUpdateInput{
		{AssessmentID: assessment.ID, ItemIDs: itemIDs, Action: bulkActionAssignOwner, UserID: &owner.ID},
		{AssessmentID: assessment.ID, ItemIDs: itemIDs, Action: bulkActionAssignReviewer, UserID: &reviewer.ID},
		{AssessmentID: assessment.ID, ItemIDs: itemIDs, Action: bulkActionSetDueDate, DueDate: &newDue},
		{AssessmentID: assessment.ID, ItemIDs: itemIDs, Action: bulkActionSetPriority, Priority: &priority},
	} {
		if err := h.services.Assessments.BulkUpdateItems(h.ctx, admin, input); err != nil {
			t.Fatalf("bulk action %s failed: %v", input.Action, err)
		}
	}

	detail, err := h.services.Items.GetDetail(h.ctx, items[0].ID.String())
	if err != nil {
		t.Fatal(err)
	}
	if !detail.Item.OwnerUserID.Valid || detail.Item.OwnerUserID.Bytes != owner.ID {
		t.Fatal("expected owner assigned")
	}
	if !detail.Item.ReviewerUserID.Valid || detail.Item.ReviewerUserID.Bytes != reviewer.ID {
		t.Fatal("expected reviewer assigned")
	}
	if detail.Item.Priority != db.ItemPriorityCritical {
		t.Fatalf("expected critical priority, got %s", detail.Item.Priority)
	}
	if !detail.Item.DueDate.Equal(newDue) {
		t.Fatalf("expected due date %s, got %s", newDue, detail.Item.DueDate)
	}
	if len(detail.Audit) != 4 {
		t.Fatalf("expected 4 audit entries, got %d", len(detail.Audit))
	}
}

func TestBulkUpdateItemsForbidsNonManagers(t *testing.T) {
	h := newIntegrationHarness(t)
	_, assessment, items := seedSingleItemAssessment(t, h, "bulk-rbac")
	editor := h.createUser(t, "Editor", "editor@example.com", db.UserRoleEditor)

	err := h.services.Assessments.BulkUpdateItems(h.ctx, editor, BulkUpdateInput{
		AssessmentID: assessment.ID,
		ItemIDs:      []uuid.UUID{items[0].ID},
		Action:       bulkActionAssignOwner,
		UserID:       &editor.ID,
	})
	if !errors.Is(err, ErrForbidden) {
		t.Fatalf("want ErrForbidden, got %v", err)
	}
}

func TestBulkUpdateItemsIsolatesCrossAssessmentAuditLogs(t *testing.T) {
	h := newIntegrationHarness(t)

	slug := fmt.Sprintf("bulk-iso-%d", time.Now().UnixNano())
	h.writeFrameworkSeed(t, slug, testFrameworkSeedYAML(slug, "1.0.0", "1.1"))
	if err := h.services.Frameworks.SeedFramework(h.ctx, slug, false); err != nil {
		t.Fatal(err)
	}

	admin := h.createAdmin(t)
	owner := h.createUser(t, "Owner", "owner@example.com", db.UserRoleEditor)
	framework := h.onlyFramework(t)
	startDate := time.Date(2026, time.April, 1, 0, 0, 0, 0, time.UTC)
	dueDate := time.Date(2026, time.April, 30, 0, 0, 0, 0, time.UTC)

	assessmentA, err := h.services.Assessments.CreateAssessment(h.ctx, admin, CreateAssessmentInput{
		FrameworkID: framework.ID, Name: "A", Scope: "Prod", StartDate: startDate, DueDate: dueDate,
	})
	if err != nil {
		t.Fatal(err)
	}
	assessmentB, err := h.services.Assessments.CreateAssessment(h.ctx, admin, CreateAssessmentInput{
		FrameworkID: framework.ID, Name: "B", Scope: "Prod", StartDate: startDate, DueDate: dueDate,
	})
	if err != nil {
		t.Fatal(err)
	}

	itemsA, err := h.services.Assessments.ListAssessmentItems(h.ctx, assessmentA.ID.String(), AssessmentItemFilters{})
	if err != nil {
		t.Fatal(err)
	}
	itemsB, err := h.services.Assessments.ListAssessmentItems(h.ctx, assessmentB.ID.String(), AssessmentItemFilters{})
	if err != nil {
		t.Fatal(err)
	}

	if err := h.services.Assessments.BulkUpdateItems(h.ctx, admin, BulkUpdateInput{
		AssessmentID: assessmentA.ID,
		ItemIDs:      []uuid.UUID{itemsA[0].ID, itemsB[0].ID},
		Action:       bulkActionAssignOwner,
		UserID:       &owner.ID,
	}); err != nil {
		t.Fatal(err)
	}

	detailB, err := h.services.Items.GetDetail(h.ctx, itemsB[0].ID.String())
	if err != nil {
		t.Fatal(err)
	}
	if detailB.Item.OwnerUserID.Valid {
		t.Fatal("expected foreign assessment item to stay unassigned")
	}
	if len(detailB.Audit) != 0 {
		t.Fatalf("expected 0 audit entries on untouched foreign item, got %d", len(detailB.Audit))
	}

	// Only foreign item IDs should return an error instead of silently reporting success.
	err = h.services.Assessments.BulkUpdateItems(h.ctx, admin, BulkUpdateInput{
		AssessmentID: assessmentA.ID,
		ItemIDs:      []uuid.UUID{itemsB[0].ID},
		Action:       bulkActionAssignOwner,
		UserID:       &owner.ID,
	})
	if !errors.Is(err, ErrInvalidInput) {
		t.Fatalf("want ErrInvalidInput when no items belong to assessment, got %v", err)
	}
}

func TestCreateCycleFromPreviousMissingAssessmentReturnsNotFound(t *testing.T) {
	h := newIntegrationHarness(t)
	admin := h.createAdmin(t)

	_, err := h.services.Assessments.CreateCycleFromPrevious(h.ctx, admin, CreateCycleInput{
		PreviousAssessmentID: uuid.New(),
		Name:                 "Next Cycle",
		Scope:                "Production",
		StartDate:            time.Date(2026, time.May, 1, 0, 0, 0, 0, time.UTC),
		DueDate:              time.Date(2026, time.May, 31, 0, 0, 0, 0, time.UTC),
	})
	if !errors.Is(err, ErrNotFound) {
		t.Fatalf("want ErrNotFound, got %v", err)
	}
}

func TestListFrameworksWithCountsExcludesItemsInInactiveGroups(t *testing.T) {
	h := newIntegrationHarness(t)

	framework, err := h.queries.CreateFramework(h.ctx, db.CreateFrameworkParams{
		Slug: "inactive-group-test", Label: "Test", Version: "1.0", Status: "active",
	})
	if err != nil {
		t.Fatal(err)
	}
	activeGroup, err := h.queries.UpsertFrameworkGroup(h.ctx, db.UpsertFrameworkGroupParams{
		FrameworkID: framework.ID, Code: "G1", Title: "Active", Summary: "S", SortOrder: 1,
	})
	if err != nil {
		t.Fatal(err)
	}
	inactiveGroup, err := h.queries.UpsertFrameworkGroup(h.ctx, db.UpsertFrameworkGroupParams{
		FrameworkID: framework.ID, Code: "G2", Title: "Inactive", Summary: "S", SortOrder: 2,
	})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := h.queries.UpsertFrameworkItem(h.ctx, db.UpsertFrameworkItemParams{
		FrameworkID: framework.ID, FrameworkGroupID: activeGroup.ID, Code: "1.1", Title: "A", Summary: "S", SortOrder: 1, AssetClass: "A", SecurityFunction: "F", Tags: []string{"t"},
	}); err != nil {
		t.Fatal(err)
	}
	if _, err := h.queries.UpsertFrameworkItem(h.ctx, db.UpsertFrameworkItemParams{
		FrameworkID: framework.ID, FrameworkGroupID: inactiveGroup.ID, Code: "2.1", Title: "B", Summary: "S", SortOrder: 2, AssetClass: "A", SecurityFunction: "F", Tags: []string{"t"},
	}); err != nil {
		t.Fatal(err)
	}
	if err := h.queries.DeactivateMissingFrameworkGroups(h.ctx, db.DeactivateMissingFrameworkGroupsParams{
		FrameworkID: framework.ID,
		Codes:       []string{"G1"},
	}); err != nil {
		t.Fatal(err)
	}

	got := h.onlyFramework(t)
	if got.GroupCount != 1 || got.ItemCount != 1 {
		t.Fatalf("expected 1 active group and 1 active item, got groups=%d items=%d", got.GroupCount, got.ItemCount)
	}
}

func TestItemUpdateRejectsOutOfRangeScore(t *testing.T) {
	h := newIntegrationHarness(t)
	admin, _, items := seedSingleItemAssessment(t, h, "item-score")
	item := items[0]

	for _, bad := range []int32{0, 6} {
		score := bad
		err := h.services.Items.Update(h.ctx, admin, UpdateItemInput{
			ID: item.ID, Status: db.AssessmentItemStatusInProgress, Priority: item.Priority, DueDate: item.DueDate, Score: &score,
		})
		if !errors.Is(err, ErrInvalidInput) {
			t.Fatalf("want ErrInvalidInput for score %d, got %v", bad, err)
		}
	}
}

func TestItemUpdateClearsBlockedReasonWhenUnblocked(t *testing.T) {
	h := newIntegrationHarness(t)
	admin, _, items := seedSingleItemAssessment(t, h, "item-blocked")
	item := items[0]

	reason := "Waiting on firewall rule"
	if err := h.services.Items.Update(h.ctx, admin, UpdateItemInput{
		ID: item.ID, Status: db.AssessmentItemStatusBlocked, Priority: item.Priority, DueDate: item.DueDate, BlockedReason: &reason,
	}); err != nil {
		t.Fatal(err)
	}
	if err := h.services.Items.Update(h.ctx, admin, UpdateItemInput{
		ID: item.ID, Status: db.AssessmentItemStatusInProgress, Priority: item.Priority, DueDate: item.DueDate, BlockedReason: &reason,
	}); err != nil {
		t.Fatal(err)
	}

	detail, err := h.services.Items.GetDetail(h.ctx, item.ID.String())
	if err != nil {
		t.Fatal(err)
	}
	if detail.Item.BlockedReason != nil {
		t.Fatalf("expected blocked reason cleared, got %q", *detail.Item.BlockedReason)
	}
}

func TestItemUpdatePreservesValidatorOnlyWhenScoreUnchanged(t *testing.T) {
	h := newIntegrationHarness(t)
	admin, _, items := seedSingleItemAssessment(t, h, "item-validator")
	owner := h.createUser(t, "Owner", "owner@example.com", db.UserRoleEditor)
	reviewer := h.createUser(t, "Reviewer", "reviewer@example.com", db.UserRoleEditor)
	item := items[0]

	initialScore := int32(4)
	if err := h.services.Items.Update(h.ctx, admin, UpdateItemInput{
		ID: item.ID, OwnerUserID: &owner.ID, ReviewerUserID: &reviewer.ID,
		Status: db.AssessmentItemStatusReadyForReview, Score: &initialScore,
		Priority: item.Priority, DueDate: item.DueDate,
	}); err != nil {
		t.Fatal(err)
	}
	if err := h.services.Items.Update(h.ctx, reviewer, UpdateItemInput{
		ID: item.ID, Status: db.AssessmentItemStatusValidated, Score: &initialScore,
	}); err != nil {
		t.Fatal(err)
	}
	afterValidate, err := h.services.Items.GetDetail(h.ctx, item.ID.String())
	if err != nil {
		t.Fatal(err)
	}

	// Admin edits notes with same score: original reviewer stays recorded.
	note := "Follow-up audit note"
	if err := h.services.Items.Update(h.ctx, admin, UpdateItemInput{
		ID: item.ID, OwnerUserID: &owner.ID, ReviewerUserID: &reviewer.ID,
		Status: db.AssessmentItemStatusValidated, Score: &initialScore,
		Priority: db.ItemPriorityHigh, DueDate: item.DueDate, Notes: &note,
	}); err != nil {
		t.Fatal(err)
	}
	afterSameScore, err := h.services.Items.GetDetail(h.ctx, item.ID.String())
	if err != nil {
		t.Fatal(err)
	}
	if !afterSameScore.Item.ValidatedBy.Valid || afterSameScore.Item.ValidatedBy.Bytes != reviewer.ID {
		t.Fatalf("expected original validator preserved, got %v", afterSameScore.Item.ValidatedBy)
	}
	if !afterSameScore.Item.ValidatedAt.Time.Equal(afterValidate.Item.ValidatedAt.Time) {
		t.Fatal("expected original validated_at preserved")
	}

	// Admin changes score on validated item: validator must update to admin.
	changedScore := int32(5)
	if err := h.services.Items.Update(h.ctx, admin, UpdateItemInput{
		ID: item.ID, OwnerUserID: &owner.ID, ReviewerUserID: &reviewer.ID,
		Status: db.AssessmentItemStatusValidated, Score: &changedScore,
		Priority: db.ItemPriorityHigh, DueDate: item.DueDate, Notes: &note,
	}); err != nil {
		t.Fatal(err)
	}
	afterScoreChange, err := h.services.Items.GetDetail(h.ctx, item.ID.String())
	if err != nil {
		t.Fatal(err)
	}
	if !afterScoreChange.Item.ValidatedBy.Valid || afterScoreChange.Item.ValidatedBy.Bytes != admin.ID {
		t.Fatalf("expected validator to update to admin after score change, got %v", afterScoreChange.Item.ValidatedBy)
	}
}

func TestItemUpdateBlocksOwnerFromRevertingValidatedItem(t *testing.T) {
	h := newIntegrationHarness(t)
	admin, _, items := seedSingleItemAssessment(t, h, "item-owner-lock")
	owner := h.createUser(t, "Owner", "owner@example.com", db.UserRoleEditor)
	reviewer := h.createUser(t, "Reviewer", "reviewer@example.com", db.UserRoleEditor)
	item := items[0]

	score := int32(4)
	if err := h.services.Items.Update(h.ctx, admin, UpdateItemInput{
		ID: item.ID, OwnerUserID: &owner.ID, ReviewerUserID: &reviewer.ID,
		Status: db.AssessmentItemStatusReadyForReview, Score: &score,
		Priority: item.Priority, DueDate: item.DueDate,
	}); err != nil {
		t.Fatal(err)
	}
	if err := h.services.Items.Update(h.ctx, reviewer, UpdateItemInput{
		ID: item.ID, Status: db.AssessmentItemStatusValidated, Score: &score,
	}); err != nil {
		t.Fatal(err)
	}

	naNote := "Trying to drop from score"
	if err := h.services.Items.Update(h.ctx, owner, UpdateItemInput{
		ID: item.ID, Status: db.AssessmentItemStatusNotApplicable, Notes: &naNote,
	}); !errors.Is(err, ErrForbidden) {
		t.Fatalf("want ErrForbidden when owner reverts validated item, got %v", err)
	}
}

func TestItemUpdateAllowsKeepingDemotedViewerAssignee(t *testing.T) {
	h := newIntegrationHarness(t)
	admin, _, items := seedSingleItemAssessment(t, h, "item-demoted-viewer")
	owner := h.createUser(t, "Owner", "owner@example.com", db.UserRoleEditor)
	otherViewer := h.createUser(t, "Other Viewer", "viewer@example.com", db.UserRoleViewer)
	item := items[0]

	if err := h.services.Items.Update(h.ctx, admin, UpdateItemInput{
		ID: item.ID, OwnerUserID: &owner.ID, Status: db.AssessmentItemStatusInProgress,
		Priority: item.Priority, DueDate: item.DueDate,
	}); err != nil {
		t.Fatal(err)
	}

	// Demote assigned owner to viewer.
	if _, err := h.services.Auth.UpdateUser(h.ctx, UpdateUserInput{
		ActorID: admin.ID, ID: owner.ID.String(), Name: owner.Name, Role: db.UserRoleViewer,
	}); err != nil {
		t.Fatal(err)
	}

	// Keeping the unchanged demoted owner while updating notes succeeds.
	note := "Status check"
	if err := h.services.Items.Update(h.ctx, admin, UpdateItemInput{
		ID: item.ID, OwnerUserID: &owner.ID, Status: db.AssessmentItemStatusInProgress,
		Priority: item.Priority, DueDate: item.DueDate, Notes: &note,
	}); err != nil {
		t.Fatalf("expected keeping unchanged demoted viewer to succeed, got %v", err)
	}

	// Assigning a different viewer is still rejected.
	if err := h.services.Items.Update(h.ctx, admin, UpdateItemInput{
		ID: item.ID, OwnerUserID: &otherViewer.ID, Status: db.AssessmentItemStatusInProgress,
		Priority: item.Priority, DueDate: item.DueDate,
	}); !errors.Is(err, ErrInvalidInput) {
		t.Fatalf("want ErrInvalidInput when assigning new viewer, got %v", err)
	}
}

func TestSeedFrameworkRejectsPathTraversal(t *testing.T) {
	h := newIntegrationHarness(t)

	if err := h.services.Frameworks.SeedFramework(h.ctx, "../go", false); !errors.Is(err, ErrInvalidInput) {
		t.Fatalf("want ErrInvalidInput for path traversal slug, got %v", err)
	}
}

func TestBulkUpdateItemsRecordsAuditLogForEveryUpdatedItem(t *testing.T) {
	h := newIntegrationHarness(t)

	slug := fmt.Sprintf("bulk-audit-batch-%d", time.Now().UnixNano())
	h.writeFrameworkSeed(t, slug, testFrameworkSeedYAML(slug, "1.0.0", "1.1", "1.2", "1.3"))
	if err := h.services.Frameworks.SeedFramework(h.ctx, slug, false); err != nil {
		t.Fatal(err)
	}

	admin := h.createAdmin(t)
	framework := h.onlyFramework(t)
	assessment, err := h.services.Assessments.CreateAssessment(h.ctx, admin, CreateAssessmentInput{
		FrameworkID: framework.ID, Name: "Batch Audit", Scope: "Prod",
		StartDate: time.Date(2026, time.April, 1, 0, 0, 0, 0, time.UTC),
		DueDate:   time.Date(2026, time.April, 30, 0, 0, 0, 0, time.UTC),
	})
	if err != nil {
		t.Fatal(err)
	}

	items, err := h.services.Assessments.ListAssessmentItems(h.ctx, assessment.ID.String(), AssessmentItemFilters{})
	if err != nil {
		t.Fatal(err)
	}
	ids := []uuid.UUID{items[0].ID, items[1].ID, items[2].ID}
	priority := db.ItemPriorityHigh

	if err := h.services.Assessments.BulkUpdateItems(h.ctx, admin, BulkUpdateInput{
		AssessmentID: assessment.ID,
		ItemIDs:      ids,
		Action:       "set_priority",
		Priority:     &priority,
	}); err != nil {
		t.Fatal(err)
	}

	for _, id := range ids {
		detail, err := h.services.Items.GetDetail(h.ctx, id.String())
		if err != nil {
			t.Fatal(err)
		}
		if len(detail.Audit) != 1 || detail.Audit[0].Action != "bulk_set_priority" {
			t.Fatalf("expected 1 bulk_set_priority audit log for item %s, got %+v", id, detail.Audit)
		}
	}
}

func seedSingleItemAssessment(t *testing.T, h *integrationHarness, prefix string) (db.User, db.Assessment, []db.ListAssessmentItemsRow) {
	t.Helper()

	slug := fmt.Sprintf("%s-%d", prefix, time.Now().UnixNano())
	h.writeFrameworkSeed(t, slug, testFrameworkSeedYAML(slug, "1.0.0", "1.1"))
	if err := h.services.Frameworks.SeedFramework(h.ctx, slug, false); err != nil {
		t.Fatal(err)
	}
	admin := h.createAdmin(t)
	framework := h.onlyFramework(t)
	assessment, err := h.services.Assessments.CreateAssessment(h.ctx, admin, CreateAssessmentInput{
		FrameworkID: framework.ID, Name: "Assessment", Scope: "Prod",
		StartDate: time.Date(2026, time.April, 1, 0, 0, 0, 0, time.UTC),
		DueDate:   time.Date(2026, time.April, 30, 0, 0, 0, 0, time.UTC),
	})
	if err != nil {
		t.Fatal(err)
	}
	items, err := h.services.Assessments.ListAssessmentItems(h.ctx, assessment.ID.String(), AssessmentItemFilters{})
	if err != nil {
		t.Fatal(err)
	}
	return admin, assessment, items
}
