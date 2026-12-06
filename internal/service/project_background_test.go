package service

import (
	"errors"
	"net/http"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/mock"
	"github.com/stretchr/testify/require"

	"github.com/sierikov/planka-mcp/internal/planka"
	"github.com/sierikov/planka-mcp/internal/unsplash"
)

// backgroundFixture is a projectsFixture whose photo source can search when
// canSearch says so, and whose project Home has the gradient ocean-dive.
func backgroundFixture(t *testing.T, canSearch bool) *projectsFixture {
	t.Helper()
	f := newProjectsFixture(t)
	f.photos.EXPECT().CanSearch().Return(canSearch).Maybe()
	projects := teamProjects()
	projects.Items[1].BackgroundType, projects.Items[1].BackgroundGradient = new("gradient"), new("ocean-dive")
	f.cardsFixture.projects.EXPECT().Projects(mock.Anything).Return(projects, nil).Maybe()
	return f
}

var lake = &unsplash.Photo{
	ID: "1Z2niiBPg5A", Filename: "unsplash-1Z2niiBPg5A.jpg", ContentType: "image/jpeg", Data: []byte("jpg"),
	Page: "https://unsplash.com/photos/1Z2niiBPg5A?utm", Attribution: "Photo by Jane Doe on Unsplash",
}

func TestSetBackgroundToAGradient(t *testing.T) {
	f := backgroundFixture(t, false)
	f.api.EXPECT().UpdateProject(mock.Anything, "pw", planka.UpdateProjectRequest{
		BackgroundType: planka.Some("gradient"), BackgroundGradient: planka.Some("sun-scream"),
	}).Return(&planka.Project{ID: "pw"}, nil).Once()

	got, err := f.projects.SetBackground(t.Context(), SetBackground{Project: "Work", Gradient: " sun-scream "})

	require.NoError(t, err)
	assert.Equal(t, &Background{Project: "Work", Type: "gradient", Gradient: "sun-scream"}, got)
}

func TestSetBackgroundThatIsAlreadySetWritesNothing(t *testing.T) {
	f := backgroundFixture(t, false)

	got, err := f.projects.SetBackground(t.Context(), SetBackground{Project: "Home", Gradient: "ocean-dive"})
	require.NoError(t, err)
	assert.Equal(t, "gradient", got.Type)

	got, err = f.projects.SetBackground(t.Context(), SetBackground{Project: "Work", None: true})
	require.NoError(t, err)
	assert.Equal(t, &Background{Project: "Work", Type: "none"}, got)
}

func TestSetBackgroundToNone(t *testing.T) {
	f := backgroundFixture(t, false)
	f.api.EXPECT().UpdateProject(mock.Anything, "ph", planka.UpdateProjectRequest{BackgroundType: planka.Null[string]()}).
		Return(&planka.Project{ID: "ph"}, nil).Once()

	got, err := f.projects.SetBackground(t.Context(), SetBackground{Project: "Home", None: true})

	require.NoError(t, err)
	assert.Equal(t, "none", got.Type)
}

// expectPhotoUpload expects the lake photo to be uploaded to Work and made
// its background.
func (f *projectsFixture) expectPhotoUpload() {
	f.api.EXPECT().CreateBackgroundImage(mock.Anything, "pw", planka.FileUpload{
		Filename: "unsplash-1Z2niiBPg5A.jpg", ContentType: "image/jpeg", Data: []byte("jpg"),
	}).Return(&planka.BackgroundImage{ID: "bg1", ProjectID: "pw"}, nil).Once()
	f.api.EXPECT().UpdateProject(mock.Anything, "pw", planka.UpdateProjectRequest{
		BackgroundType: planka.Some("image"), BackgroundImageID: planka.Some("bg1"),
	}).Return(&planka.Project{ID: "pw"}, nil).Once()
}

func TestSetBackgroundToAnUnsplashLink(t *testing.T) {
	f := backgroundFixture(t, false)
	f.photos.EXPECT().Link(mock.Anything, "https://unsplash.com/photos/green-hills-1Z2niiBPg5A").Return(lake, nil).Once()
	f.expectPhotoUpload()

	got, err := f.projects.SetBackground(t.Context(), SetBackground{Project: "Work", Unsplash: "https://unsplash.com/photos/green-hills-1Z2niiBPg5A"})

	require.NoError(t, err)
	assert.Equal(t, &Background{Project: "Work", Type: "image", ImageID: "bg1", Photo: lake.Page, Attribution: lake.Attribution}, got)
}

func TestSetBackgroundRefuses(t *testing.T) {
	for name, tc := range map[string]struct {
		in   SetBackground
		want string
	}{
		"nothing":          {SetBackground{Project: "Work"}, "give exactly one of gradient, unsplash and none"},
		"two":              {SetBackground{Project: "Work", Gradient: "old-lime", None: true}, "give exactly one of gradient, unsplash and none"},
		"unknown gradient": {SetBackground{Project: "Work", Gradient: "rainbow"}, `unknown gradient "rainbow"; gradients: old-lime, ocean-dive`},
	} {
		t.Run(name, func(t *testing.T) {
			f := newProjectsFixture(t)

			_, err := f.projects.SetBackground(t.Context(), tc.in)

			require.Error(t, err)
			assert.Contains(t, err.Error(), tc.want)
		})
	}
}

func TestSetBackgroundPassesOnAPhotoError(t *testing.T) {
	f := backgroundFixture(t, false)
	f.photos.EXPECT().Link(mock.Anything, "x").Return(nil, errors.New(`"x" is not a link`)).Once()

	_, err := f.projects.SetBackground(t.Context(), SetBackground{Project: "Work", Unsplash: "x"})

	require.EqualError(t, err, `"x" is not a link`)
}

func TestSetBackgroundExplainsPlankasRefusals(t *testing.T) {
	f := backgroundFixture(t, false)
	f.photos.EXPECT().Link(mock.Anything, mock.Anything).Return(lake, nil)
	f.api.EXPECT().CreateBackgroundImage(mock.Anything, "pw", mock.Anything).Return(nil, apiError(http.StatusNotFound)).Once()

	_, err := f.projects.SetBackground(t.Context(), SetBackground{Project: "Work", Unsplash: "link"})
	require.Error(t, err)
	assert.Contains(t, err.Error(), `only a project manager of the project can change the background of project "Work"`)

	f.api.EXPECT().CreateBackgroundImage(mock.Anything, "pw", mock.Anything).Return(&planka.BackgroundImage{ID: "bg2"}, nil).Once()
	f.api.EXPECT().UpdateProject(mock.Anything, "pw", mock.Anything).Return(nil, apiError(http.StatusBadGateway)).Once()

	_, err = f.projects.SetBackground(t.Context(), SetBackground{Project: "Work", Unsplash: "link"})
	require.Error(t, err)
	assert.Contains(t, err.Error(), `the photo is in the image gallery of project "Work" (id bg2), but making it the background failed`)
}

var hills = unsplash.Found{
	ID: "1Z2niiBPg5A", Description: "green hills", Image: "https://images.unsplash.com/photo-1?w=400",
	Page: "https://unsplash.com/photos/1Z2niiBPg5A?utm", Photographer: "Jane Doe", Profile: "https://unsplash.com/@jane?utm",
}

func TestBackgroundsListsTheCurrentOneAndTheGradients(t *testing.T) {
	f := backgroundFixture(t, false)

	got, err := f.projects.Backgrounds(t.Context(), FindBackgrounds{Project: "Home"})

	require.NoError(t, err)
	assert.Equal(t, &BackgroundChoices{
		ProjectID: "ph", Project: "Home",
		Current:   Background{Project: "Home", Type: "gradient", Gradient: "ocean-dive"},
		Gradients: BackgroundGradients,
	}, got, "without search, Unsplash is not asked")

	got, err = f.projects.Backgrounds(t.Context(), FindBackgrounds{Project: "Work"})
	require.NoError(t, err)
	assert.Equal(t, Background{Project: "Work", Type: "none"}, got.Current)
}

func TestBackgroundsShowsAPhotoBackgroundByItsImage(t *testing.T) {
	f := newProjectsFixture(t)
	projects := teamProjects()
	projects.Items[0].BackgroundType, projects.Items[0].BackgroundImageID = new("image"), new("bg9")
	f.cardsFixture.projects.EXPECT().Projects(mock.Anything).Return(projects, nil).Once()

	got, err := f.projects.Backgrounds(t.Context(), FindBackgrounds{Project: "Work"})

	require.NoError(t, err)
	assert.Equal(t, Background{Project: "Work", Type: "image", ImageID: "bg9"}, got.Current)
}

func TestBackgroundsFindsPhotos(t *testing.T) {
	f := backgroundFixture(t, true)
	f.photos.EXPECT().Search(mock.Anything, "green hills", 2).
		Return(&unsplash.Results{Photos: []unsplash.Found{hills}, Page: 2, More: true}, nil).Once()

	got, err := f.projects.Backgrounds(t.Context(), FindBackgrounds{Project: "Work", Search: " green hills ", Page: 2})

	require.NoError(t, err)
	assert.Equal(t, "green hills", got.Search)
	assert.Equal(t, []unsplash.Found{hills}, got.Photos)
	assert.Equal(t, 2, got.Page)
	assert.True(t, got.More)
	assert.Equal(t, BackgroundGradients, got.Gradients, "the gradients come with the photos")
}

func TestBackgroundsStartsOnPageOne(t *testing.T) {
	f := backgroundFixture(t, true)
	f.photos.EXPECT().Search(mock.Anything, "hills", 1).Return(&unsplash.Results{Page: 1}, nil).Once()

	got, err := f.projects.Backgrounds(t.Context(), FindBackgrounds{Project: "Work", Search: "hills"})

	require.NoError(t, err)
	assert.Equal(t, 1, got.Page)
}

func TestBackgroundsRefuses(t *testing.T) {
	for name, tc := range map[string]struct {
		in        FindBackgrounds
		canSearch bool
		want      string
	}{
		"search, no key":  {FindBackgrounds{Project: "Work", Search: "hills"}, false, "set UNSPLASH_ACCESS_KEY"},
		"page, no search": {FindBackgrounds{Project: "Work", Page: 2}, true, "page needs search"},
		"negative page":   {FindBackgrounds{Project: "Work", Search: "hills", Page: -1}, true, "pages count from 1"},
		"unknown project": {FindBackgrounds{Project: "Garden"}, true, `no project "Garden"`},
		"search too long": {FindBackgrounds{Project: "Work", Search: strings.Repeat("a", 201)}, true, "at most 200 characters"},
	} {
		t.Run(name, func(t *testing.T) {
			f := backgroundFixture(t, tc.canSearch)

			_, err := f.projects.Backgrounds(t.Context(), tc.in)

			require.Error(t, err)
			assert.Contains(t, err.Error(), tc.want)
		})
	}
}

func TestBackgroundsPassesOnAnUnsplashError(t *testing.T) {
	f := backgroundFixture(t, true)
	f.photos.EXPECT().Search(mock.Anything, "hills", 1).Return(nil, errors.New("used up its hourly requests")).Once()

	_, err := f.projects.Backgrounds(t.Context(), FindBackgrounds{Project: "Work", Search: "hills"})

	require.EqualError(t, err, "used up its hourly requests")
}
