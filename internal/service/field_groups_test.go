package service

import (
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/mock"
	"github.com/stretchr/testify/require"

	"github.com/sierikov/planka-mcp/internal/planka"
)

type groupsFixture struct {
	*cardsFixture
	api    *MockFieldGroupsAPI
	groups *FieldGroups
}

func newGroupsFixture(t *testing.T) *groupsFixture {
	t.Helper()
	f := &groupsFixture{cardsFixture: newCardsFixture(t), api: NewMockFieldGroupsAPI(t)}
	f.groups = NewFieldGroups(f.svc, f.api)
	return f
}

// groupProjects is synthProjects with project Work's group Context (Servers
// affected, Services affected).
func groupProjects() *planka.ProjectsResponse {
	p := contextProjects()
	p.Included.BaseCustomFieldGroups[0].ProjectID = "pw"
	return p
}

// boardRead expects b to be read once, under its lock, after Projects.
func (f *groupsFixture) boardRead(projects *planka.ProjectsResponse, b *planka.BoardResponse) {
	f.projects.EXPECT().Projects(mock.Anything).Return(projects, nil)
	f.planka.EXPECT().Board(mock.Anything, b.Item.ID).Return(b, nil).Once()
}

// cardRead expects the reads of a write to card Alpha on B1: B1 to find it,
// B1 again under the lock, then the card.
func (f *groupsFixture) cardRead(projects *planka.ProjectsResponse, b *planka.BoardResponse, card *planka.CardResponse) {
	f.projects.EXPECT().Projects(mock.Anything).Return(projects, nil)
	f.planka.EXPECT().Board(mock.Anything, "b1").Return(b, nil).Times(2)
	f.planka.EXPECT().Card(mock.Anything, "c1").Return(card, nil).Once()
}

var onB1 = GroupPlace{Board: "B1"}

func TestCreateProjectGroupWithFields(t *testing.T) {
	f := newGroupsFixture(t)
	f.projects.EXPECT().Projects(mock.Anything).Return(synthProjects(), nil)
	f.api.EXPECT().CreateBaseCustomFieldGroup(mock.Anything, "pw", "Context").
		Return(&planka.BaseCustomFieldGroup{ID: "bg", ProjectID: "pw", Name: "Context"}, nil).Once()
	f.api.EXPECT().CreateBaseCustomField(mock.Anything, "bg", planka.CreateCustomFieldRequest{Position: 65536, Name: "Servers affected", ShowOnFrontOfCard: true}).
		Return(&planka.CustomField{ID: "f1", Name: "Servers affected", Position: 65536, ShowOnFrontOfCard: true}, nil).Once()
	f.api.EXPECT().CreateBaseCustomField(mock.Anything, "bg", planka.CreateCustomFieldRequest{Position: 131072, Name: "Services affected"}).
		Return(&planka.CustomField{ID: "f2", Name: "Services affected", Position: 131072}, nil).Once()

	got, err := f.groups.Create(t.Context(), CreateFieldGroup{
		Where: GroupPlace{Project: "work"}, Name: " Context ",
		Fields: []NewField{{Name: "Servers affected", ShowOnFrontOfCard: true}, {Name: " Services affected "}},
	})

	require.NoError(t, err)
	assert.Equal(t, &FieldGroupResult{ID: "bg", Name: "Context", On: `project "Work"`, Fields: []FieldInfo{
		{Name: "Servers affected", ShowOnFrontOfCard: true}, {Name: "Services affected"},
	}}, got)
}

func TestCreateCardGroupFromAProjectGroup(t *testing.T) {
	f := newGroupsFixture(t)
	f.cardRead(groupProjects(), writeBoard(), cardOf(nil))
	f.api.EXPECT().CreateCardCustomFieldGroup(mock.Anything, "c1", planka.CreateCustomFieldGroupRequest{Position: 65536, BaseCustomFieldGroupID: new("base-ctx")}).
		Return(&planka.CustomFieldGroup{ID: "g-new", CardID: new("c1"), BaseCustomFieldGroupID: new("base-ctx")}, nil).Once()

	got, err := f.groups.Create(t.Context(), CreateFieldGroup{Where: GroupPlace{Card: "Alpha", Board: "B1"}, From: "context"})

	require.NoError(t, err)
	assert.Equal(t, &FieldGroupResult{
		ID: "g-new", Name: "Context", On: `card "Alpha" on board "B1"`, From: "Context",
		Fields: []FieldInfo{{Name: "Servers affected"}, {Name: "Services affected"}},
	}, got)
}

func TestCreateBoardGroupAfterAnother(t *testing.T) {
	f := newGroupsFixture(t)
	f.boardRead(synthProjects(), fieldBoard())
	f.api.EXPECT().CreateBoardCustomFieldGroup(mock.Anything, "b1", planka.CreateCustomFieldGroupRequest{Position: 1.5, Name: new("Notes")}).
		Return(&planka.CustomFieldGroup{ID: "gn", BoardID: new("b1"), Name: new("Notes"), Position: 1.5}, nil).Once()
	f.api.EXPECT().CreateCustomField(mock.Anything, "gn", planka.CreateCustomFieldRequest{Position: 65536, Name: "Contact"}).
		Return(&planka.CustomField{ID: "fc", CustomFieldGroupID: "gn", Name: "Contact", Position: 65536}, nil).Once()

	got, err := f.groups.Create(t.Context(), CreateFieldGroup{
		Where: onB1, Name: "Notes", Fields: []NewField{{Name: "Contact"}}, Place: ListPlace{After: "interview"},
	})

	require.NoError(t, err)
	assert.Equal(t, []FieldInfo{{Name: "Contact"}}, got.Fields)
}

func TestCreateFieldGroupRefuses(t *testing.T) {
	tests := []struct {
		name  string
		in    CreateFieldGroup
		reads func(*groupsFixture)
		want  string
	}{
		{name: "no name", in: CreateFieldGroup{Where: onB1}, want: "give the group a name, or from"},
		{name: "fields with from", in: CreateFieldGroup{Where: onB1, From: "Context", Fields: []NewField{{Name: "X"}}},
			want: "has that group's fields: leave fields out"},
		{name: "field twice", in: CreateFieldGroup{Where: onB1, Name: "G", Fields: []NewField{{Name: "A"}, {Name: "a "}}},
			want: `field "a" is given twice`},
		{name: "two places", in: CreateFieldGroup{Where: GroupPlace{Project: "Work", Board: "B1"}, Name: "G"},
			want: "give project for a project group, or board or card for theirs, not both"},
		{name: "no place", in: CreateFieldGroup{Name: "G"}, want: "say where the group is"},
		{
			name: "a board group's name on a card", in: CreateFieldGroup{Where: GroupPlace{Card: "Alpha", Board: "B1"}, Name: "interview"},
			reads: func(f *groupsFixture) { f.cardRead(synthProjects(), fieldBoard(), cardOf(nil)) },
			want:  `board "B1" has a custom field group "Interview", and every card of the board has its fields: pick another name`,
		},
		{
			name: "a name the board has", in: CreateFieldGroup{Where: onB1, Name: "Offer"},
			reads: func(f *groupsFixture) { f.boardRead(synthProjects(), fieldBoard()) },
			want:  `board "B1" already has a custom field group "Offer" (id go): pick another name`,
		},
		{
			name: "unknown project group", in: CreateFieldGroup{Where: onB1, From: "Nope"},
			reads: func(f *groupsFixture) { f.boardRead(groupProjects(), writeBoard()) },
			want:  `no project group "Nope" on project "Work"; valid project groups: Context; make one with create_custom_field_group project="Work"`,
		},
		{
			name: "a project group from another", in: CreateFieldGroup{Where: GroupPlace{Project: "Work"}, From: "Context"},
			reads: func(f *groupsFixture) { f.projects.EXPECT().Projects(mock.Anything).Return(groupProjects(), nil) },
			want:  "a project group is not made from another",
		},
		{
			name: "a place among project groups", in: CreateFieldGroup{Where: GroupPlace{Project: "Work"}, Name: "G", Place: ListPlace{After: "Context"}},
			reads: func(f *groupsFixture) { f.projects.EXPECT().Projects(mock.Anything).Return(groupProjects(), nil) },
			want:  "a project's groups have no order",
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			f := newGroupsFixture(t)
			if tt.reads != nil {
				tt.reads(f)
			}

			_, err := f.groups.Create(t.Context(), tt.in)

			require.Error(t, err)
			assert.Contains(t, err.Error(), tt.want)
		})
	}
}

func TestUpdateGroupRenamesMovesEditsAndAddsFields(t *testing.T) {
	f := newGroupsFixture(t)
	f.boardRead(synthProjects(), fieldBoard())
	f.api.EXPECT().UpdateCustomFieldGroup(mock.Anything, "gi", planka.UpdateCustomFieldGroupRequest{
		Name: planka.Some("Interviews"), Position: planka.Some(65538.0),
	}).Return(&planka.CustomFieldGroup{ID: "gi", BoardID: new("b1"), Name: new("Interviews"), Position: 65538}, nil).Once()
	f.api.EXPECT().UpdateCustomField(mock.Anything, "fi-stage", planka.UpdateCustomFieldRequest{
		Name: planka.Some("Round"), ShowOnFrontOfCard: planka.Some(true),
	}).Return(&planka.CustomField{ID: "fi-stage", CustomFieldGroupID: "gi", Name: "Round", Position: 2, ShowOnFrontOfCard: true}, nil).Once()
	f.api.EXPECT().UpdateCustomField(mock.Anything, "fi-date", planka.UpdateCustomFieldRequest{Position: planka.Some(65538.0)}).
		Return(&planka.CustomField{ID: "fi-date", CustomFieldGroupID: "gi", Name: "Date", Position: 65538}, nil).Once()
	f.api.EXPECT().CreateCustomField(mock.Anything, "gi", planka.CreateCustomFieldRequest{Position: 131074, Name: "Notes"}).
		Return(&planka.CustomField{ID: "fi-notes", CustomFieldGroupID: "gi", Name: "Notes", Position: 131074}, nil).Once()

	got, err := f.groups.Update(t.Context(), UpdateFieldGroup{
		Where: onB1, Group: "interview", Name: new("Interviews"), Place: ListPlace{After: "Offer"},
		Fields: []FieldChange{
			{Field: "stage", Name: new("Round"), ShowOnFrontOfCard: new(true)},
			{Field: "Date", Place: ListPlace{After: "round"}},
		},
		AddFields: []NewField{{Name: "Notes"}},
	})

	require.NoError(t, err)
	assert.Equal(t, &FieldGroupResult{ID: "gi", Name: "Interviews", On: `board "B1"`, Fields: []FieldInfo{
		{Name: "Round", ShowOnFrontOfCard: true}, {Name: "Date"}, {Name: "Notes"},
	}}, got)
}

func TestUpdateProjectGroupRenamesIt(t *testing.T) {
	f := newGroupsFixture(t)
	f.projects.EXPECT().Projects(mock.Anything).Return(groupProjects(), nil)
	f.api.EXPECT().UpdateBaseCustomFieldGroup(mock.Anything, "base-ctx", "Scope").
		Return(&planka.BaseCustomFieldGroup{ID: "base-ctx", ProjectID: "pw", Name: "Scope"}, nil).Once()

	got, err := f.groups.Update(t.Context(), UpdateFieldGroup{Where: GroupPlace{Project: "Work"}, Group: "Context", Name: new("Scope")})

	require.NoError(t, err)
	assert.Equal(t, "Scope", got.Name)
	assert.Len(t, got.Fields, 2)
}

func TestUpdateFieldGroupRefuses(t *testing.T) {
	ownContext := cardOf(nil)
	ownContext.Included.CustomFieldGroups = []planka.CustomFieldGroup{{ID: "gx", CardID: new("c1"), BaseCustomFieldGroupID: new("base-ctx"), Position: 1}}
	tests := []struct {
		name  string
		in    UpdateFieldGroup
		reads func(*groupsFixture)
		want  string
	}{
		{name: "nothing", in: UpdateFieldGroup{Where: onB1, Group: "Interview"}, want: "nothing to change"},
		{name: "a field change without a change", in: UpdateFieldGroup{Where: onB1, Group: "Interview", Fields: []FieldChange{{Field: "Date"}}},
			want: `nothing to change for field "Date"`},
		{
			name: "fields of a group made from a project group", in: UpdateFieldGroup{
				Where: GroupPlace{Card: "Alpha", Board: "B1"}, Group: "Context", AddFields: []NewField{{Name: "Owner"}},
			},
			reads: func(f *groupsFixture) { f.cardRead(groupProjects(), writeBoard(), ownContext) },
			want:  `change them with project="Work" group="Context"`,
		},
		{
			name: "a field name the group has", in: UpdateFieldGroup{Where: onB1, Group: "Interview", Fields: []FieldChange{{Field: "Stage", Name: new("date")}}},
			reads: func(f *groupsFixture) { f.boardRead(synthProjects(), fieldBoard()) },
			want:  `group "Interview" already has a field "Date" (id fi-date): pick another name`,
		},
		{
			name: "a new field the group has", in: UpdateFieldGroup{Where: onB1, Group: "Interview", AddFields: []NewField{{Name: "stage"}}},
			reads: func(f *groupsFixture) { f.boardRead(synthProjects(), fieldBoard()) },
			want:  `the group already has a field "Stage" (id fi-stage)`,
		},
		{
			name: "an unknown field", in: UpdateFieldGroup{Where: onB1, Group: "Interview", Fields: []FieldChange{{Field: "When", Name: new("X")}}},
			reads: func(f *groupsFixture) { f.boardRead(synthProjects(), fieldBoard()) },
			want:  `no custom field "When" on group "Interview" on board "B1"; valid custom fields: Date, Stage`,
		},
		{
			name: "a project group's name on a board", in: UpdateFieldGroup{Where: onB1, Group: "Context", Name: new("X")},
			reads: func(f *groupsFixture) { f.boardRead(groupProjects(), writeBoard()) },
			want:  `"Context" is a group of project "Work": to change it, give project instead of board`,
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			f := newGroupsFixture(t)
			if tt.reads != nil {
				tt.reads(f)
			}

			_, err := f.groups.Update(t.Context(), tt.in)

			require.Error(t, err)
			assert.Contains(t, err.Error(), tt.want)
		})
	}
}

func TestDeleteBoardGroupWithValues(t *testing.T) {
	withValues := func() *planka.BoardResponse {
		b := fieldBoard()
		b.Included.CustomFieldValues = []planka.CustomFieldValue{value("gi", "fi-date", "2026-11-06"), value("go", "fo-date", "x")}
		return b
	}
	t.Run("refused without with_values", func(t *testing.T) {
		f := newGroupsFixture(t)
		f.boardRead(synthProjects(), withValues())

		_, err := f.groups.Delete(t.Context(), DeleteFieldGroup{Where: onB1, Group: "Interview"})

		require.EqualError(t, err, `custom field group "Interview" holds 1 value on cards of board "B1", and deleting it deletes them too, for good: `+
			"set with_values=true to delete it anyway")
	})
	t.Run("deleted with it", func(t *testing.T) {
		f := newGroupsFixture(t)
		f.boardRead(synthProjects(), withValues())
		f.api.EXPECT().DeleteCustomFieldGroup(mock.Anything, "gi").Return(nil).Once()

		got, err := f.groups.Delete(t.Context(), DeleteFieldGroup{Where: onB1, Group: "Interview", WithValues: true})

		require.NoError(t, err)
		assert.Equal(t, &DeletedFieldGroup{ID: "gi", Name: "Interview", On: `board "B1"`, Group: true, Fields: []string{"Date", "Stage"}, Values: 1}, got)
	})
}

func TestDeleteProjectGroupCountsTheGroupsMadeFromIt(t *testing.T) {
	b1 := contextBoard()
	b1.Included.CustomFieldValues = []planka.CustomFieldValue{value("gx-c1", "bf-servers", "nas")}
	serve := func(f *groupsFixture) {
		f.projects.EXPECT().Projects(mock.Anything).Return(groupProjects(), nil)
		f.planka.EXPECT().Board(mock.Anything, "b1").Return(b1, nil).Once()
		f.planka.EXPECT().Board(mock.Anything, "b2").Return(synthBoard("b2", "pw", "B2"), nil).Once()
	}
	t.Run("refused without with_values", func(t *testing.T) {
		f := newGroupsFixture(t)
		serve(f)

		_, err := f.groups.Delete(t.Context(), DeleteFieldGroup{Where: GroupPlace{Project: "Work"}, Group: "Context"})

		require.EqualError(t, err, `project group "Context" is used by 3 groups (card "Alpha" on board "B1", card "Beta" on board "B1", `+
			`card "Gamma" on board "B1"), which hold 1 value; deleting it deletes them too, for good: set with_values=true to delete it anyway`)
	})
	t.Run("deleted with them", func(t *testing.T) {
		f := newGroupsFixture(t)
		serve(f)
		f.api.EXPECT().DeleteBaseCustomFieldGroup(mock.Anything, "base-ctx").Return(nil).Once()

		got, err := f.groups.Delete(t.Context(), DeleteFieldGroup{Where: GroupPlace{Project: "Work"}, Group: "Context", WithValues: true})

		require.NoError(t, err)
		assert.Len(t, got.Groups, 3)
		assert.Equal(t, 1, got.Values)
		assert.True(t, got.Group)
	})
}

func TestDeleteFieldsOfAGroup(t *testing.T) {
	f := newGroupsFixture(t)
	f.boardRead(synthProjects(), fieldBoard())
	f.api.EXPECT().DeleteCustomField(mock.Anything, "fi-stage").Return(nil).Once()

	got, err := f.groups.Delete(t.Context(), DeleteFieldGroup{Where: onB1, Group: "Interview", Fields: []string{"stage"}})

	require.NoError(t, err)
	assert.Equal(t, &DeletedFieldGroup{ID: "gi", Name: "Interview", On: `board "B1"`, Fields: []string{"Stage"}}, got)
}

func TestDeleteFieldsOfAGroupMadeFromAProjectGroupIsRefused(t *testing.T) {
	f := newGroupsFixture(t)
	b := writeBoard()
	b.Included.CustomFieldGroups = []planka.CustomFieldGroup{{ID: "gb", BoardID: new("b1"), BaseCustomFieldGroupID: new("base-ctx")}}
	f.boardRead(groupProjects(), b)

	_, err := f.groups.Delete(t.Context(), DeleteFieldGroup{Where: onB1, Group: "Context", Fields: []string{"Servers affected"}})

	require.Error(t, err)
	assert.Contains(t, err.Error(), `delete it with project="Work" group="Context"`)
}

func TestGetBoardListsTheBoardsAndTheProjectsGroups(t *testing.T) {
	f := newCardsFixture(t)
	b := fieldBoard()
	b.Included.CustomFieldGroups = append(b.Included.CustomFieldGroups,
		planka.CustomFieldGroup{ID: "gb", BoardID: new("b1"), BaseCustomFieldGroupID: new("base-ctx"), Position: 3},
		planka.CustomFieldGroup{ID: "gx-c1", CardID: new("c1"), BaseCustomFieldGroupID: new("base-ctx"), Position: 1})
	f.projects.EXPECT().Projects(mock.Anything).Return(groupProjects(), nil).Once()
	f.planka.EXPECT().Board(mock.Anything, "b1").Return(b, nil).Once()

	got, err := f.svc.catalog.GetBoard(t.Context(), "B1", "")

	require.NoError(t, err)
	context := FieldGroupSummary{Name: "Context", Fields: []string{"Servers affected", "Services affected"}}
	fromContext := context
	fromContext.From = "Context"
	assert.Equal(t, []FieldGroupSummary{
		{Name: "Interview", Fields: []string{"Date", "Stage"}},
		{Name: "Offer", Fields: []string{"Date"}},
		fromContext,
	}, got.FieldGroups)
	assert.Equal(t, []FieldGroupSummary{context}, got.ProjectFieldGroups)
}
