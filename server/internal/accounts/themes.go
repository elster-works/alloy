package accounts

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"time"

	"github.com/zekurio/alloy/server/internal/httpx"
)

// Theme limits.
const (
	MaxUserThemes             = 50
	MaxThemeVariants          = 8
	ThemeNameMaxLength        = 48
	ThemeVariantNameMaxLength = 32
)

var (
	userThemeIDPattern    = regexp.MustCompile(`^custom-[0-9a-f]{8,32}$`)
	themeVariantIDPattern = regexp.MustCompile(`^[a-z0-9][a-z0-9:-]{0,79}$`)
	variantIDPattern      = regexp.MustCompile(`^[a-z0-9]{1,16}$`)
	hexColorPattern       = regexp.MustCompile(`^#[0-9a-f]{6}$`)
)

// ValidUserThemeID reports whether id is a custom theme id.
func ValidUserThemeID(id string) bool { return userThemeIDPattern.MatchString(id) }

// ThemePreferences is the ThemePreferences schema.
type ThemePreferences struct {
	Mode  string `json:"mode"`
	Light string `json:"light"`
	Dark  string `json:"dark"`
}

// Validate checks the preferences against the schema, collecting issues.
func (p ThemePreferences) Validate() error {
	v := httpx.NewValidator("request body")
	v.Check(p.Mode == "system" || p.Mode == "light" || p.Mode == "dark", "mode", "Must be one of: system, light, dark")
	v.Check(themeVariantIDPattern.MatchString(p.Light), "light", "Invalid theme variant id")
	v.Check(themeVariantIDPattern.MatchString(p.Dark), "dark", "Invalid theme variant id")
	return v.Err()
}

// ThemeColors is the UserThemeColors schema: every role optional, unknown
// roles rejected (see DecodeThemeInput). Fields are in the order editors
// list the roles, which is also the order they are stored in.
type ThemeColors struct {
	Background       *string `json:"background,omitempty"`
	Surface          *string `json:"surface,omitempty"`
	SurfaceRaised    *string `json:"surfaceRaised,omitempty"`
	SurfaceSunken    *string `json:"surfaceSunken,omitempty"`
	Input            *string `json:"input,omitempty"`
	Border           *string `json:"border,omitempty"`
	BorderStrong     *string `json:"borderStrong,omitempty"`
	BorderEmphasis   *string `json:"borderEmphasis,omitempty"`
	Text             *string `json:"text,omitempty"`
	TextMuted        *string `json:"textMuted,omitempty"`
	TextDim          *string `json:"textDim,omitempty"`
	TextFaint        *string `json:"textFaint,omitempty"`
	Accent           *string `json:"accent,omitempty"`
	AccentForeground *string `json:"accentForeground,omitempty"`
	AccentHover      *string `json:"accentHover,omitempty"`
	AccentActive     *string `json:"accentActive,omitempty"`
	AccentDim        *string `json:"accentDim,omitempty"`
	Success          *string `json:"success,omitempty"`
	Warning          *string `json:"warning,omitempty"`
	Danger           *string `json:"danger,omitempty"`
	Info             *string `json:"info,omitempty"`
	Live             *string `json:"live,omitempty"`
}

func (c *ThemeColors) roles() []struct {
	name  string
	value *string
} {
	return []struct {
		name  string
		value *string
	}{
		{"background", c.Background}, {"surface", c.Surface}, {"surfaceRaised", c.SurfaceRaised},
		{"surfaceSunken", c.SurfaceSunken}, {"input", c.Input}, {"border", c.Border},
		{"borderStrong", c.BorderStrong}, {"borderEmphasis", c.BorderEmphasis}, {"text", c.Text},
		{"textMuted", c.TextMuted}, {"textDim", c.TextDim}, {"textFaint", c.TextFaint},
		{"accent", c.Accent}, {"accentForeground", c.AccentForeground}, {"accentHover", c.AccentHover},
		{"accentActive", c.AccentActive}, {"accentDim", c.AccentDim}, {"success", c.Success},
		{"warning", c.Warning}, {"danger", c.Danger}, {"info", c.Info}, {"live", c.Live},
	}
}

// ThemeVariant is the UserThemeVariant schema.
type ThemeVariant struct {
	ID         string      `json:"id"`
	Name       *string     `json:"name"`
	Appearance string      `json:"appearance"`
	Colors     ThemeColors `json:"colors"`
}

// ThemeInput is the SaveMyThemeRequest schema.
type ThemeInput struct {
	Name     string         `json:"name"`
	Variants []ThemeVariant `json:"variants"`
	Guided   bool           `json:"guided"`
}

// Theme is the UserTheme schema.
type Theme struct {
	ID       string         `json:"id"`
	Name     string         `json:"name"`
	Variants []ThemeVariant `json:"variants"`
	Guided   bool           `json:"guided"`
}

// rawThemeInput decodes with presence checks: required fields must be sent,
// and colors may hold only known roles.
type rawThemeInput struct {
	Name     *string            `json:"name"`
	Variants *[]rawThemeVariant `json:"variants"`
	Guided   *bool              `json:"guided"`
}

type rawThemeVariant struct {
	ID         *string                    `json:"id"`
	Name       httpx.Optional[string]     `json:"name"`
	Appearance *string                    `json:"appearance"`
	Colors     map[string]json.RawMessage `json:"colors"`
}

var knownColorRoles = func() map[string]bool {
	var c ThemeColors
	out := map[string]bool{}
	for _, role := range c.roles() {
		out[role.name] = true
	}
	return out
}()

// ParseThemeInput validates a SaveMyThemeRequest (or a stored theme),
// trims its strings, and returns every issue at once. where names the part
// in the error ("request body").
func ParseThemeInput(data []byte, where string) (ThemeInput, error) {
	var raw rawThemeInput
	if err := json.Unmarshal(data, &raw); err != nil {
		var typeErr *json.UnmarshalTypeError
		if errors.As(err, &typeErr) {
			return ThemeInput{}, httpx.ValidationFailed(where, httpx.Issue{Path: typeErr.Field, Message: "Invalid type"})
		}
		return ThemeInput{}, httpx.ValidationFailed(where, httpx.Issue{Message: "Malformed JSON"})
	}
	return raw.validate(where)
}

func (raw rawThemeInput) validate(where string) (ThemeInput, error) {
	v := httpx.NewValidator(where)
	var out ThemeInput
	if v.Check(raw.Name != nil, "name", "Required") {
		out.Name = strings.TrimSpace(*raw.Name)
		n := httpx.JSLength(out.Name)
		v.Check(n >= 1 && n <= ThemeNameMaxLength, "name",
			fmt.Sprintf("Must be between 1 and %d characters", ThemeNameMaxLength))
	}
	if v.Check(raw.Guided != nil, "guided", "Required") {
		out.Guided = *raw.Guided
	}
	if v.Check(raw.Variants != nil, "variants", "Required") {
		variants := *raw.Variants
		v.Check(len(variants) >= 1 && len(variants) <= MaxThemeVariants, "variants",
			fmt.Sprintf("Must have between 1 and %d variants", MaxThemeVariants))
		seen := map[string]bool{}
		unique := true
		out.Variants = make([]ThemeVariant, 0, len(variants))
		for i, rv := range variants {
			path := "variants." + strconv.Itoa(i)
			variant := ThemeVariant{}
			if v.Check(rv.ID != nil, path+".id", "Required") {
				variant.ID = *rv.ID
				v.Check(variantIDPattern.MatchString(variant.ID), path+".id", "Invalid variant id")
				if seen[variant.ID] {
					unique = false
				}
				seen[variant.ID] = true
			}
			if v.Check(rv.Name.Set, path+".name", "Required") && !rv.Name.Null {
				name := strings.TrimSpace(rv.Name.Value)
				n := httpx.JSLength(name)
				v.Check(n >= 1 && n <= ThemeVariantNameMaxLength, path+".name",
					fmt.Sprintf("Must be between 1 and %d characters", ThemeVariantNameMaxLength))
				variant.Name = &name
			}
			if v.Check(rv.Appearance != nil, path+".appearance", "Required") {
				variant.Appearance = *rv.Appearance
				v.Check(variant.Appearance == "light" || variant.Appearance == "dark",
					path+".appearance", "Must be one of: light, dark")
			}
			if v.Check(rv.Colors != nil, path+".colors", "Required") {
				variant.Colors = parseColors(v, path+".colors", rv.Colors)
			}
			out.Variants = append(out.Variants, variant)
		}
		v.Check(unique, "variants", "variant ids must be unique")
	}
	if err := v.Err(); err != nil {
		return ThemeInput{}, err
	}
	return out, nil
}

func parseColors(v *httpx.Validator, path string, raw map[string]json.RawMessage) ThemeColors {
	values := map[string]*string{}
	names := make([]string, 0, len(raw))
	for role := range raw {
		names = append(names, role)
	}
	sort.Strings(names)
	for _, role := range names {
		value := raw[role]
		if !knownColorRoles[role] {
			v.Add(path+"."+role, "Unknown color role")
			continue
		}
		var color string
		if err := json.Unmarshal(value, &color); err != nil || !hexColorPattern.MatchString(color) {
			v.Add(path+"."+role, "Expected a lowercase #rrggbb color")
			continue
		}
		values[role] = &color
	}
	return ThemeColors{
		Background: values["background"], Surface: values["surface"], SurfaceRaised: values["surfaceRaised"],
		SurfaceSunken: values["surfaceSunken"], Input: values["input"], Border: values["border"],
		BorderStrong: values["borderStrong"], BorderEmphasis: values["borderEmphasis"], Text: values["text"],
		TextMuted: values["textMuted"], TextDim: values["textDim"], TextFaint: values["textFaint"],
		Accent: values["accent"], AccentForeground: values["accentForeground"], AccentHover: values["accentHover"],
		AccentActive: values["accentActive"], AccentDim: values["accentDim"], Success: values["success"],
		Warning: values["warning"], Danger: values["danger"], Info: values["info"], Live: values["live"],
	}
}

// ListUserThemes lists the user's themes, oldest first, so a new theme
// joins the end. A stored theme that no longer fits the schema (say, after
// a role is renamed) is left out rather than failing the whole list.
func (s *Service) ListUserThemes(ctx context.Context, userID string) ([]Theme, error) {
	rows, err := s.pool.Query(ctx,
		`select id, name, variants, guided from user_theme where user_id = $1 order by created_at, id`, userID)
	if err != nil {
		return nil, fmt.Errorf("list themes: %w", err)
	}
	defer rows.Close()
	themes := []Theme{}
	for rows.Next() {
		var (
			id, name string
			variants []byte
			guided   bool
		)
		if err := rows.Scan(&id, &name, &variants, &guided); err != nil {
			return nil, fmt.Errorf("list themes: %w", err)
		}
		if theme, ok := storedTheme(id, name, variants, guided); ok {
			themes = append(themes, theme)
		}
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("list themes: %w", err)
	}
	return themes, nil
}

// storedTheme checks a stored row against the schema.
func storedTheme(id, name string, variants []byte, guided bool) (Theme, bool) {
	if !ValidUserThemeID(id) {
		return Theme{}, false
	}
	var rawVariants []rawThemeVariant
	if err := json.Unmarshal(variants, &rawVariants); err != nil {
		return Theme{}, false
	}
	input, err := rawThemeInput{Name: &name, Variants: &rawVariants, Guided: &guided}.validate("theme")
	if err != nil {
		return Theme{}, false
	}
	return Theme{ID: id, Name: input.Name, Variants: input.Variants, Guided: input.Guided}, true
}

// ThemeLimitReached is the 409 for a new theme beyond MaxUserThemes.
func ThemeLimitReached() *httpx.Error {
	return httpx.NewError(http.StatusConflict, "theme_limit_reached",
		fmt.Sprintf("You can save up to %d themes.", MaxUserThemes))
}

// SaveUserTheme replaces the user's theme with this id, or adds it while
// they have fewer than MaxUserThemes (ThemeLimitReached otherwise).
func (s *Service) SaveUserTheme(ctx context.Context, userID, id string, input ThemeInput) (Theme, error) {
	variants, err := json.Marshal(input.Variants)
	if err != nil {
		return Theme{}, err
	}
	now := time.Now()
	theme := Theme{ID: id, Name: input.Name, Variants: input.Variants, Guided: input.Guided}
	tag, err := s.pool.Exec(ctx,
		`update user_theme set name = $3, variants = $4::jsonb, guided = $5, updated_at = $6
		 where user_id = $1 and id = $2`,
		userID, id, input.Name, string(variants), input.Guided, now)
	if err != nil {
		return Theme{}, fmt.Errorf("update theme: %w", err)
	}
	if tag.RowsAffected() > 0 {
		return theme, nil
	}

	// Simultaneous first saves can each pass this check; the limit only
	// bounds storage, so going over by a theme or two is fine.
	var count int
	if err := s.pool.QueryRow(ctx,
		`select count(*) from user_theme where user_id = $1`, userID,
	).Scan(&count); err != nil {
		return Theme{}, fmt.Errorf("count themes: %w", err)
	}
	if count >= MaxUserThemes {
		return Theme{}, ThemeLimitReached()
	}
	_, err = s.pool.Exec(ctx,
		`insert into user_theme (user_id, id, name, variants, guided) values ($1, $2, $3, $4::jsonb, $5)
		 on conflict (user_id, id) do update
		 set name = excluded.name, variants = excluded.variants, guided = excluded.guided, updated_at = $6`,
		userID, id, input.Name, string(variants), input.Guided, now)
	if err != nil {
		return Theme{}, fmt.Errorf("insert theme: %w", err)
	}
	return theme, nil
}

// DeleteUserTheme deletes the user's theme with this id. A theme that is
// already gone, say deleted from another device, is fine.
func (s *Service) DeleteUserTheme(ctx context.Context, userID, id string) error {
	_, err := s.pool.Exec(ctx, `delete from user_theme where user_id = $1 and id = $2`, userID, id)
	if err != nil {
		return fmt.Errorf("delete theme: %w", err)
	}
	return nil
}
