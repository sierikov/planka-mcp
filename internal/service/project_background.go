package service

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"slices"
	"strings"
	"unicode/utf8"

	"github.com/sierikov/planka-mcp/internal/planka"
	"github.com/sierikov/planka-mcp/internal/unsplash"
)

// BackgroundGradients are the gradients Planka 2.1 and 2.2 offer as a
// project background.
var BackgroundGradients = []string{
	"old-lime", "ocean-dive", "tzepesch-style", "jungle-mesh", "strawberry-dust", "purple-rose", "sun-scream",
	"warm-rust", "sky-change", "green-eyes", "blue-xchange", "blood-orange", "sour-peel", "green-ninja",
	"algae-green", "coral-reef", "steel-grey", "heat-waves", "velvet-lounge", "purple-rain", "blue-steel",
	"blueish-curve", "prism-light", "green-mist", "red-curtain",
}

// Background types, as Planka names them; "none" is a project without one.
const (
	backgroundGradient = "gradient"
	backgroundImage    = "image"
	backgroundNone     = "none"
)

// maxSearch bounds the words of a photo search, in characters.
const maxSearch = 200

// SetBackground sets the background of Project (ID or name) to exactly one
// of: a Gradient, the photo an Unsplash link names, or None. A photo is picked
// from what Backgrounds shows, so the user has seen it.
type SetBackground struct {
	Project            string
	Gradient, Unsplash string
	None               bool
}

// Background is a project's background after a change. Type is gradient,
// image or none. Photo links to the Unsplash photo and Attribution names its
// photographer, when known.
type Background struct {
	Project, Type, Gradient, ImageID string
	Photo, Attribution               string
}

// SetBackground changes a project's background. A photo is fetched from
// Unsplash, uploaded to the project's image gallery, where the images it
// replaces stay, and then made the background.
func (s *Projects) SetBackground(ctx context.Context, in SetBackground) (*Background, error) {
	in.Gradient, in.Unsplash = strings.TrimSpace(in.Gradient), strings.TrimSpace(in.Unsplash)
	if err := checkBackground(in); err != nil {
		return nil, err
	}
	resp, err := s.cards.catalog.projects.Projects(ctx)
	if err != nil {
		return nil, err
	}
	p, err := pickProject(resp, in.Project)
	if err != nil {
		return nil, err
	}
	switch {
	case in.None:
		out := &Background{Project: p.Name, Type: backgroundNone}
		if p.BackgroundType == nil {
			return out, nil
		}
		return out, s.patchBackground(ctx, p, planka.UpdateProjectRequest{BackgroundType: planka.Null[string]()})
	case in.Gradient != "":
		out := &Background{Project: p.Name, Type: backgroundGradient, Gradient: in.Gradient}
		if deref(p.BackgroundType) == backgroundGradient && deref(p.BackgroundGradient) == in.Gradient {
			return out, nil
		}
		patch := planka.UpdateProjectRequest{BackgroundType: planka.Some(backgroundGradient), BackgroundGradient: planka.Some(in.Gradient)}
		return out, s.patchBackground(ctx, p, patch)
	}
	return s.setPhoto(ctx, p, in)
}

// setPhoto fetches the photo in links to, uploads it to the project and makes
// it the background.
func (s *Projects) setPhoto(ctx context.Context, p planka.Project, in SetBackground) (*Background, error) {
	photo, err := s.photos.Link(ctx, in.Unsplash)
	if err != nil {
		return nil, err
	}
	img, err := s.api.CreateBackgroundImage(ctx, p.ID, planka.FileUpload{Filename: photo.Filename, ContentType: photo.ContentType, Data: photo.Data})
	if err != nil {
		var api *planka.APIError
		if errors.As(err, &api) && api.Status == http.StatusUnprocessableEntity {
			return nil, fmt.Errorf("the photo was refused by Planka (HTTP 422): %s", api.Body)
		}
		return nil, managerOnly(err, fmt.Sprintf("change the background of project %q", p.Name))
	}
	patch := planka.UpdateProjectRequest{BackgroundType: planka.Some(backgroundImage), BackgroundImageID: planka.Some(img.ID)}
	if err := s.patchBackground(ctx, p, patch); err != nil {
		return nil, fmt.Errorf("the photo is in the image gallery of project %q (id %s), but making it the background failed: %w", p.Name, img.ID, err)
	}
	return &Background{Project: p.Name, Type: backgroundImage, ImageID: img.ID, Photo: photo.Page, Attribution: photo.Attribution}, nil
}

func (s *Projects) patchBackground(ctx context.Context, p planka.Project, patch planka.UpdateProjectRequest) error {
	if _, err := s.api.UpdateProject(ctx, p.ID, patch); err != nil {
		return managerOnly(err, fmt.Sprintf("change the background of project %q", p.Name))
	}
	return nil
}

// checkBackground checks that exactly one background is given, before
// anything is read.
func checkBackground(in SetBackground) error {
	given := 0
	for _, set := range []bool{in.Gradient != "", in.Unsplash != "", in.None} {
		if set {
			given++
		}
	}
	if given != 1 {
		return errors.New("give exactly one of gradient, unsplash and none")
	}
	if in.Gradient != "" && !slices.Contains(BackgroundGradients, in.Gradient) {
		return fmt.Errorf("unknown gradient %q; gradients: %s", in.Gradient, strings.Join(BackgroundGradients, ", "))
	}
	return nil
}

// FindBackgrounds asks what the background of Project (ID or name) can be:
// Planka's gradients, and with Search, a Page of the Unsplash photos found for
// those words, counted from 1 (0 is the first).
type FindBackgrounds struct {
	Project, Search string
	Page            int
}

// BackgroundChoices are a project's current background and what it can be
// set to: every gradient, and the photos a search found, when there was one.
// More says whether the search has more pages.
type BackgroundChoices struct {
	ProjectID, Project string
	Current            Background
	Gradients          []string
	Search             string
	Photos             []unsplash.Found
	Page               int
	More               bool
}

// Backgrounds lists a project's current background and the ones it can have,
// for the user to see and pick from. Photos are only listed, never fetched:
// set_project_background fetches the one picked.
func (s *Projects) Backgrounds(ctx context.Context, in FindBackgrounds) (*BackgroundChoices, error) {
	in.Search = strings.TrimSpace(in.Search)
	switch {
	case in.Search != "" && !s.photos.CanSearch():
		return nil, unsplash.ErrNoKey
	case in.Search == "" && in.Page > 1:
		return nil, errors.New("page needs search: pages are of the photos found for some words")
	case in.Page < 0:
		return nil, fmt.Errorf("page %d: pages count from 1", in.Page)
	case utf8.RuneCountInString(in.Search) > maxSearch:
		return nil, fmt.Errorf("search is %d characters long: give at most %d characters", utf8.RuneCountInString(in.Search), maxSearch)
	}
	resp, err := s.cards.catalog.projects.Projects(ctx)
	if err != nil {
		return nil, err
	}
	p, err := pickProject(resp, in.Project)
	if err != nil {
		return nil, err
	}
	out := &BackgroundChoices{ProjectID: p.ID, Project: p.Name, Current: current(p), Gradients: BackgroundGradients}
	if in.Search == "" {
		return out, nil
	}
	found, err := s.photos.Search(ctx, in.Search, max(in.Page, 1))
	if err != nil {
		return nil, err
	}
	out.Search, out.Photos, out.Page, out.More = in.Search, found.Photos, found.Page, found.More
	return out, nil
}

// current is a project's background as Planka has it.
func current(p planka.Project) Background {
	switch deref(p.BackgroundType) {
	case backgroundGradient:
		return Background{Project: p.Name, Type: backgroundGradient, Gradient: deref(p.BackgroundGradient)}
	case backgroundImage:
		return Background{Project: p.Name, Type: backgroundImage, ImageID: deref(p.BackgroundImageID)}
	}
	return Background{Project: p.Name, Type: backgroundNone}
}
