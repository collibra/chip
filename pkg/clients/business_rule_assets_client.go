package clients

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/url"
	"strconv"
	"strings"

	"github.com/google/uuid"
)

// businessRuleAssetTypePublicID is the DGC public id of the Business Rule asset
// type, resolved to a type UUID before searching so the lookup cannot match a
// same-named asset of another type.
const businessRuleAssetTypePublicID = "BusinessRule"

// closestBusinessRuleMatches caps the suggestions offered for an unknown name.
const closestBusinessRuleMatches = 5

// BusinessRuleAssetMatch is one Business Rule asset matched by name.
type BusinessRuleAssetMatch struct {
	ID          string
	DisplayName string
	DomainName  string
}

// ResolveBusinessRuleAssetRefs turns a caller's Business Rule references — each
// either an asset UUID or an exact asset name — into the UUIDs the DQ rule
// template API expects.
//
// A UUID is checked to exist and to be a Business Rule asset, so a wrong id is
// caught before the write rather than as the DQ API's generic 400. A reference
// that cannot be resolved to exactly one Business Rule asset is reported in
// problems as a sentence the agent can act on, naming the closest matches for an
// unknown name; ids is only complete when problems is empty. A non-nil error
// means the lookup itself failed.
func ResolveBusinessRuleAssetRefs(ctx context.Context, collibraHttpClient *http.Client, refs []string) (ids []string, problems []string, err error) {
	if len(refs) == 0 {
		return nil, nil, nil
	}
	assetType, err := GetAssetTypeByPublicID(ctx, collibraHttpClient, businessRuleAssetTypePublicID)
	if err != nil {
		return nil, nil, fmt.Errorf("resolve Business Rule asset type: %w", err)
	}
	seen := make(map[string]bool, len(refs))
	for _, raw := range refs {
		ref := strings.TrimSpace(raw)
		if ref == "" {
			continue
		}
		id, problem, err := resolveBusinessRuleAssetRef(ctx, collibraHttpClient, ref, assetType.ID)
		if err != nil {
			return nil, nil, err
		}
		if problem != "" {
			problems = append(problems, problem)
			continue
		}
		if !seen[id] {
			seen[id] = true
			ids = append(ids, id)
		}
	}
	return ids, problems, nil
}

func resolveBusinessRuleAssetRef(ctx context.Context, collibraHttpClient *http.Client, ref, businessRuleTypeID string) (id, problem string, err error) {
	if _, parseErr := uuid.Parse(ref); parseErr == nil {
		problem, err := checkBusinessRuleAssetID(ctx, collibraHttpClient, ref, businessRuleTypeID)
		return ref, problem, err
	}
	matches, err := findBusinessRuleAssets(ctx, collibraHttpClient, ref, businessRuleTypeID, "EXACT", 50)
	if err != nil {
		return "", "", fmt.Errorf("looking up Business Rule asset %q: %w", ref, err)
	}
	switch len(matches) {
	case 0:
		closest, err := findBusinessRuleAssets(ctx, collibraHttpClient, ref, businessRuleTypeID, "ANYWHERE", closestBusinessRuleMatches)
		if err != nil {
			return "", "", fmt.Errorf("looking up Business Rule assets like %q: %w", ref, err)
		}
		return "", notFoundProblem(ref, closest), nil
	case 1:
		return matches[0].ID, "", nil
	default:
		return "", fmt.Sprintf("%d Business Rule assets are named %q (%s) — pass the UUID of the one you mean instead of the name",
			len(matches), ref, describeBusinessRuleMatches(matches)), nil
	}
}

func notFoundProblem(ref string, closest []BusinessRuleAssetMatch) string {
	if len(closest) == 0 {
		return fmt.Sprintf("no Business Rule asset is named %q and none has a similar name — check the name, or pass the asset's UUID", ref)
	}
	names := make([]string, 0, len(closest))
	for _, m := range closest {
		names = append(names, fmt.Sprintf("%q (%s)", m.DisplayName, m.ID))
	}
	return fmt.Sprintf("no Business Rule asset is named %q; closest matches: %s", ref, strings.Join(names, ", "))
}

// checkBusinessRuleAssetID returns a problem sentence when id is not an existing
// Business Rule asset, or "" when it is.
func checkBusinessRuleAssetID(ctx context.Context, collibraHttpClient *http.Client, id, businessRuleTypeID string) (string, error) {
	asset, err := GetAssetIdentity(ctx, collibraHttpClient, id)
	if errors.Is(err, ErrAssetNotFound) {
		return fmt.Sprintf("no asset has the UUID %s — check the id, or pass the Business Rule asset's exact name instead", id), nil
	}
	if err != nil {
		return "", fmt.Errorf("looking up asset %s: %w", id, err)
	}
	if asset.Type.ID != businessRuleTypeID {
		return fmt.Sprintf("asset %s (%q) is a %s, not a Business Rule asset — only Business Rule assets can be linked to a rule template",
			id, asset.Name, asset.Type.Name), nil
	}
	return "", nil
}

// findBusinessRuleAssets searches Business Rule assets by name —
// GET /rest/2.0/assets filtered to the Business Rule asset type. matchMode is
// the DGC nameMatchMode (EXACT, ANYWHERE, ...).
func findBusinessRuleAssets(ctx context.Context, collibraHttpClient *http.Client, name, businessRuleTypeID, matchMode string, limit int) ([]BusinessRuleAssetMatch, error) {
	params := url.Values{}
	params.Set("name", name)
	params.Set("nameMatchMode", matchMode)
	params.Set("typeId", businessRuleTypeID)
	params.Set("limit", strconv.Itoa(limit))

	req, err := http.NewRequestWithContext(ctx, http.MethodGet, "/rest/2.0/assets?"+params.Encode(), nil)
	if err != nil {
		return nil, fmt.Errorf("failed to create request: %w", err)
	}
	req.Header.Set("Accept", "application/json")
	body, err := executeRequest(collibraHttpClient, req)
	if err != nil {
		return nil, err
	}

	var resp struct {
		Results []struct {
			ID          string `json:"id"`
			DisplayName string `json:"displayName"`
			Domain      struct {
				Name string `json:"name"`
			} `json:"domain"`
		} `json:"results"`
	}
	if err := json.Unmarshal(body, &resp); err != nil {
		return nil, fmt.Errorf("failed to parse assets response: %w", err)
	}
	matches := make([]BusinessRuleAssetMatch, 0, len(resp.Results))
	for _, r := range resp.Results {
		matches = append(matches, BusinessRuleAssetMatch{ID: r.ID, DisplayName: r.DisplayName, DomainName: r.Domain.Name})
	}
	return matches, nil
}

// describeBusinessRuleMatches renders ambiguous matches as "uuid in domain" so
// the agent can pick one without another round trip.
func describeBusinessRuleMatches(matches []BusinessRuleAssetMatch) string {
	described := make([]string, 0, len(matches))
	for _, m := range matches {
		if m.DomainName != "" {
			described = append(described, fmt.Sprintf("%s in domain %q", m.ID, m.DomainName))
			continue
		}
		described = append(described, m.ID)
	}
	return strings.Join(described, "; ")
}
