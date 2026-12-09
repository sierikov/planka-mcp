// Package tools is the MCP wiring of the Planka server: typed input structs,
// one service call per tool, compact output shaping and error text. It talks
// to the services through the interfaces declared here.
package tools

import (
	"context"

	"github.com/sierikov/planka-mcp/internal/service"
)

// CatalogService finds boards and reads one as a kanban.
type CatalogService interface {
	ListBoards(ctx context.Context, query string) ([]service.ProjectBoards, error)
	GetBoard(ctx context.Context, ref, list string) (*service.Board, error)
}

// CardService reads and writes cards.
type CardService interface {
	Search(ctx context.Context, q service.SearchQuery) ([]service.CardSummary, int, error)
	Get(ctx context.Context, ref service.CardRef, commentsLimit int) (*service.Card, error)
	Comments(ctx context.Context, ref service.CardRef, before string, limit int) ([]service.Comment, bool, error)
	Create(ctx context.Context, in service.CreateCard) (*service.WriteResult, error)
	Move(ctx context.Context, in service.MoveCard) (*service.WriteResult, error)
	Update(ctx context.Context, in service.UpdateCard) (*service.WriteResult, error)
	Delete(ctx context.Context, ref service.CardRef) (*service.CardSummary, error)
	EditDescription(ctx context.Context, in service.EditDescription) (*service.EditedDescription, error)
}

// CommentService adds, changes and deletes comments.
type CommentService interface {
	Add(ctx context.Context, ref service.CardRef, text string) (*service.AddedComment, error)
	Update(ctx context.Context, id, text string) error
	Delete(ctx context.Context, id string) error
}

// TaskService adds, changes and deletes checklists and their tasks.
type TaskService interface {
	Add(ctx context.Context, ref service.CardRef, taskList string, items []service.TaskInput) (*service.TaskList, error)
	Update(ctx context.Context, card service.CardRef, items []service.TaskUpdate) ([]service.Task, error)
	Delete(ctx context.Context, ids []string) error
	CreateChecklist(ctx context.Context, in service.CreateChecklist) (*service.ChecklistResult, error)
	UpdateChecklist(ctx context.Context, in service.UpdateChecklist) (*service.ChecklistResult, error)
	DeleteChecklist(ctx context.Context, card service.CardRef, checklist string, withTasks bool) (*service.DeletedChecklist, error)
}

// ListService adds, changes and deletes the lists (columns) of a board.
type ListService interface {
	Create(ctx context.Context, in service.CreateList) (*service.ListResult, error)
	Update(ctx context.Context, in service.UpdateList) (*service.ListResult, error)
	Delete(ctx context.Context, board, list string) (*service.DeletedList, error)
}

// AttachmentService adds, changes, deletes and reads the files and links on
// cards.
type AttachmentService interface {
	Add(ctx context.Context, in service.AddAttachment) (*service.Attachment, error)
	Update(ctx context.Context, in service.UpdateAttachment) (*service.Attachment, error)
	Delete(ctx context.Context, card service.CardRef, attachment string) (*service.Attachment, error)
	Read(ctx context.Context, card service.CardRef, attachment string, offset int) (*service.AttachmentContent, error)
}

// LabelService creates, changes and deletes the labels of a board.
type LabelService interface {
	Create(ctx context.Context, in service.CreateLabel) (*service.LabelResult, error)
	Update(ctx context.Context, in service.UpdateLabel) (*service.LabelResult, error)
	Delete(ctx context.Context, board, label string, fromCards bool) (*service.DeletedLabel, error)
}

// CustomFieldService sets and clears a card's custom field values.
type CustomFieldService interface {
	Set(ctx context.Context, ref service.CardRef, values map[string]string) ([]service.CustomFieldGroup, error)
}

// FieldGroupService creates, changes and deletes groups of custom fields and
// their fields.
type FieldGroupService interface {
	Create(ctx context.Context, in service.CreateFieldGroup) (*service.FieldGroupResult, error)
	Update(ctx context.Context, in service.UpdateFieldGroup) (*service.FieldGroupResult, error)
	Delete(ctx context.Context, in service.DeleteFieldGroup) (*service.DeletedFieldGroup, error)
}

// BoardService creates, renames and deletes boards, and manages their members.
type BoardService interface {
	Create(ctx context.Context, in service.CreateBoard) (*service.Board, error)
	Rename(ctx context.Context, board, name string) (*service.BoardRef, error)
	Delete(ctx context.Context, board string, withCards bool) (*service.DeletedBoard, error)
	AddMember(ctx context.Context, in service.AddMember) (*service.Member, error)
	UpdateMember(ctx context.Context, in service.UpdateMember) (*service.Member, error)
	RemoveMember(ctx context.Context, board, person string) (*service.Member, error)
}

// ProjectService creates, changes and deletes projects, shows and sets their
// backgrounds, and manages their managers.
type ProjectService interface {
	Create(ctx context.Context, in service.CreateProject) (*service.ProjectResult, error)
	Update(ctx context.Context, in service.UpdateProject) (*service.ProjectResult, error)
	Delete(ctx context.Context, project string) (*service.ProjectResult, error)
	AddManager(ctx context.Context, project, person string) (*service.ProjectManager, error)
	RemoveManager(ctx context.Context, project, person string) (*service.ProjectManager, error)
	SetBackground(ctx context.Context, in service.SetBackground) (*service.Background, error)
	Backgrounds(ctx context.Context, in service.FindBackgrounds) (*service.BackgroundChoices, error)
}

// Deps are the services the tools call. Every service is required.
type Deps struct {
	Catalog      CatalogService
	Cards        CardService
	Comments     CommentService
	Tasks        TaskService
	Lists        ListService
	Attachments  AttachmentService
	Labels       LabelService
	CustomFields CustomFieldService
	FieldGroups  FieldGroupService
	Boards       BoardService
	Projects     ProjectService

	// PublicURL is the base of the card links in results ("" leaves them out).
	PublicURL string
	// Notice is added to the server instructions: the update notice in stdio
	// mode, or "".
	Notice string
	// Uploads offers add_attachment's path: the server runs on the user's own
	// machine (stdio), so local files are the user's. Without it the tool
	// attaches links only.
	Uploads bool
	// PhotoSearch offers search_backgrounds' Unsplash photos and
	// set_project_background's photo page links: both need an Unsplash
	// access key. Without it only gradients and image links are offered.
	PhotoSearch bool
}
