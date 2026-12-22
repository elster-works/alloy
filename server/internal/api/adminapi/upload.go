package adminapi

import (
	"context"
	"fmt"
	"io"
	"mime/multipart"
	"net/http"
	"os"

	"github.com/elster-works/funkbild/server/internal/games"
	"github.com/elster-works/funkbild/server/internal/httpx"
	"github.com/elster-works/funkbild/server/internal/imageupload"
	"github.com/elster-works/funkbild/server/internal/media"
)

const (
	// bodySlack is what an upload body may carry beyond its images: form
	// boundaries, part headers and the text fields.
	bodySlack = 16 << 10
	// maxTextField bounds what is read of one text form field. The longest
	// legal value (a 120-character name) is far below it; anything longer
	// fails validation from the truncated value.
	maxTextField = 4 << 10
)

// Only hero and grid use placeholders. An unavailable BlurHash does not
// block an otherwise valid upload.
func (a *API) prepareAsset(ctx context.Context, role string, image *imageupload.File, maxBytes int64) (games.PreparedAsset, error) {
	asset := games.PreparedAsset{Role: role}
	if image.Size > maxBytes {
		return asset, imageupload.TooLarge("Image", maxBytes)
	}
	var frame media.ImageTransform
	switch role {
	case games.RoleHero:
		frame = media.GameHero
	case games.RoleGrid:
		frame = media.GameGrid
	case games.RoleLogo:
		frame = media.GameLogo
	default:
		frame = media.GameIcon
	}
	path, err := image.Transform(ctx, a.Media, a.TempDir, frame, a.Logger.With("role", role))
	if err != nil {
		return asset, err
	}
	asset.Path = path
	if role == games.RoleHero || role == games.RoleGrid {
		if hash, err := a.Media.ImageBlurHash(ctx, path); err == nil {
			asset.BlurHash = &hash
		}
	}
	return asset, nil
}

// prefixed puts the form part's name in front of an image error, so the
// admin sees which image failed ("hero: Unsupported image type").
func prefixed(role string, err error) error {
	if apiErr, ok := httpx.AsError(err); ok {
		out := *apiErr
		out.Message = role + ": " + apiErr.Message
		return &out
	}
	return err
}

// replaceGameAsset takes the raw image as the body. The game is looked up
// before the image is processed, the store checks again under its row lock.
func (a *API) replaceGameAsset(w http.ResponseWriter, r *http.Request, gameID, role string) error {
	maxBytes := a.Config.UploadLimits().GameAssetMaxBytes
	body := http.MaxBytesReader(w, r.Body, maxBytes+bodySlack)
	upload, err := imageupload.Spool(a.TempDir, body, r.Header.Get("Content-Type"), maxBytes)
	if err != nil {
		return err
	}
	defer upload.Remove()

	if _, err := a.Games.ArtworkSource(r.Context(), gameID); err != nil {
		return err
	}
	prepared, err := a.prepareAsset(r.Context(), role, upload, maxBytes)
	if err != nil {
		return err
	}
	defer os.Remove(prepared.Path) //nolint:errcheck
	item, err := a.Games.UploadAsset(r.Context(), gameID, prepared)
	return httpx.OKResult(w, item, err)
}

// createForm is the CreateAdminGameRequest form as received.
type createForm struct {
	name, releaseDate      *string
	nameIsFile, dateIsFile bool
	images                 map[string]*imageupload.File // a nil entry is a text field
}

func (f *createForm) remove() {
	for _, image := range f.images {
		image.Remove()
	}
}

// createGame makes a custom game and its artwork in one request, so a game
// never exists without the artwork the admin picked. Every image is checked
// and processed, in role order, before the row exists.
func (a *API) createGame(w http.ResponseWriter, r *http.Request) error {
	maxBytes := a.Config.UploadLimits().GameAssetMaxBytes
	r.Body = http.MaxBytesReader(w, r.Body, int64(len(games.AssetRoles))*maxBytes+bodySlack)
	form := &createForm{images: map[string]*imageupload.File{}}
	defer form.remove()
	err := httpx.ReadMultipart(r, func(part *multipart.Part) error {
		return a.readCreatePart(part, form, maxBytes)
	})
	if err != nil {
		return err
	}

	v := httpx.NewValidator("request body")
	var in games.CustomGame
	switch {
	case form.nameIsFile:
		v.Add("name", "Expected string")
	case form.name == nil:
		v.Add("name", "Required")
	default:
		in.Name = checkTrimmed(v, "name", *form.name, gameNameMaxLength)
	}
	switch {
	case form.dateIsFile:
		v.Add("releaseDate", "Expected string")
	case form.releaseDate != nil:
		in.ReleaseDate = new(releaseDate(v, *form.releaseDate))
	}
	for _, role := range games.AssetRoles {
		if file, sent := form.images[role]; sent && file == nil {
			v.Add(role, "Expected an uploaded image file")
		}
	}
	if err := v.Err(); err != nil {
		return err
	}

	for _, role := range games.AssetRoles {
		image := form.images[role]
		if image == nil {
			continue
		}
		prepared, err := a.prepareAsset(r.Context(), role, image, maxBytes)
		if err != nil {
			return prefixed(role, err)
		}
		defer os.Remove(prepared.Path) //nolint:errcheck
		in.Assets = append(in.Assets, prepared)
		// The original is no longer needed once processed.
		image.Remove()
	}

	item, err := a.Games.CreateCustom(r.Context(), in)
	if err != nil {
		return err
	}
	return httpx.Created(w, item)
}

// Images go to temporary files, text fields are read bounded and a field
// sent twice keeps its last value.
func (a *API) readCreatePart(part *multipart.Part, form *createForm, maxBytes int64) error {
	field := part.FormName()
	isFile := part.FileName() != ""
	switch {
	case games.IsAssetRole(field):
		form.images[field].Remove()
		if !isFile {
			form.images[field] = nil
			return drain(part)
		}
		image, err := imageupload.Spool(a.TempDir, part, part.Header.Get("Content-Type"), maxBytes)
		if err != nil {
			return err
		}
		form.images[field] = image
		return nil
	case field == "name" || field == "releaseDate":
		value, err := readText(part)
		if err != nil {
			return err
		}
		if field == "name" {
			form.name, form.nameIsFile = &value, isFile
		} else {
			form.releaseDate, form.dateIsFile = &value, isFile
		}
		return nil
	}
	return drain(part)
}

func readText(part *multipart.Part) (string, error) {
	data, err := io.ReadAll(io.LimitReader(part, maxTextField))
	if err == nil {
		err = drain(part)
	}
	if err != nil {
		return "", fmt.Errorf("read form field: %w", err)
	}
	return string(data), nil
}

func drain(r io.Reader) error {
	_, err := io.Copy(io.Discard, r)
	return err
}
