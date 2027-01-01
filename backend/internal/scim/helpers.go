package scim

import (
	"cmp"
	"encoding/json/jsontext"
	"encoding/json/v2"
	"errors"
	"maps"
	"net/http"
	"regexp"
	"slices"
	"strconv"
	"strings"

	kit "kit.getarcane.app"

	"getarcane.dev/arcane/v3/internal/database"
	"getarcane.dev/types/v3"
)

type (
	scimError struct {
		Detail   string   `json:"detail,omitempty"`
		ScimType string   `json:"scimType,omitempty"`
		Status   string   `json:"status"`
		Schemas  []string `json:"schemas"`
		status   int
	}

	patchPath struct {
		filter    *emailFilter
		raw       string
		attribute string
		sub       string
	}

	userDefaults struct {
		displayName string
		disabled    bool
	}

	emailFilter struct {
		attribute string
		value     string
	}
)

const (
	contentType  = "application/scim+json"
	maxResults   = 100
	maxBodyBytes = 1 << 20
)

var (
	filterPattern     = regexp.MustCompile(`(?i)^\s*(?:urn:ietf:params:scim:schemas:core:2\.0:(?:User|Group):)?(userName|externalId|displayName)\s+eq\s+("(?:[^"\\]|\\.)*")\s*$`)
	memberPathPattern = regexp.MustCompile(`(?i)^members\[\s*value\s+eq\s+"([^"]*)"\s*\]$`)
	pathPattern       = regexp.MustCompile(`^([A-Za-z][\w$-]*)(?:\[([^\]]+)\])?(?:\.([A-Za-z][\w$-]*))?$`)
	enterprisePath    = regexp.MustCompile(`(?i)^urn:ietf:params:scim:schemas:extension:enterprise:2\.0:User` +
		`(?::(?:employeeNumber|costCenter|organization|division|department|manager(?:\.(?:value|displayName|\$ref))?))?$`)
	emailFilterPattern = regexp.MustCompile(`(?i)^\s*(type|value|primary)\s+eq\s+("(?:[^"\\]|\\.)*"|true|false)\s*$`)
	caseInsensitive    = json.MatchCaseInsensitiveNames(true)
)

func newScimError(status int, scimType, detail string) *scimError {
	return &scimError{
		Schemas:  []string{types.ScimSchemaError},
		Detail:   detail,
		ScimType: scimType,
		Status:   strconv.Itoa(status),
		status:   status,
	}
}

func (e *scimError) Error() string { return e.Detail }

func (e *scimError) GetStatus() int { return e.status }

func (e *scimError) ContentType(string) string { return contentType }

func containsFold(values []string, want string) bool {
	return slices.ContainsFunc(values, func(v string) bool { return strings.EqualFold(v, want) })
}

// RFC 7644 §3.10: attribute names may be qualified with the schema URN.
func stripSchema(name string) string {
	for _, schema := range []string{types.ScimSchemaUser, types.ScimSchemaGroup} {
		prefix := schema + ":"
		if len(name) > len(prefix) && strings.EqualFold(name[:len(prefix)], prefix) {
			return name[len(prefix):]
		}
	}
	return name
}

func splitList(value string) []string {
	var out []string
	for item := range strings.SplitSeq(value, ",") {
		if item = strings.TrimSpace(item); item != "" {
			out = append(out, item)
		}
	}
	return out
}

func decodeBody(body []byte, v any) error {
	if err := json.Unmarshal(body, v, caseInsensitive); err != nil {
		return newScimError(http.StatusBadRequest, "invalidSyntax", "request body is not valid SCIM JSON")
	}
	return nil
}

// shortcut: only `eq` filters on the given attributes are supported; extend the grammar if an IdP needs more.
func parseFilter(filter string, attributes ...string) (string, string, error) {
	if strings.TrimSpace(filter) == "" {
		return "", "", nil
	}
	match := filterPattern.FindStringSubmatch(filter)
	if len(match) < 3 || !containsFold(attributes, match[1]) {
		return "", "", newScimError(http.StatusBadRequest, "invalidFilter", "only eq filters on "+strings.Join(attributes, " and ")+" are supported")
	}
	var value string
	if err := json.Unmarshal([]byte(match[2]), &value); err != nil {
		return "", "", newScimError(http.StatusBadRequest, "invalidFilter", "filter value is not a valid string")
	}
	return strings.ToLower(match[1]), value, nil
}

func toResource(u *database.User, baseURL string) types.ScimUser {
	displayName := kit.FromPtr(u.DisplayName)
	name := types.ScimName{Formatted: displayName, GivenName: kit.FromPtr(u.ScimGivenName), FamilyName: kit.FromPtr(u.ScimFamilyName)} //exhaustruct:enforce
	var emails []types.ScimEmail
	if email := kit.FromPtr(u.Email); email != "" {
		emails = []types.ScimEmail{{Value: email, Type: kit.FromPtr(u.ScimEmailType), Primary: true}}
	}
	return types.ScimUser{ //exhaustruct:enforce
		Schemas:     []string{types.ScimSchemaUser},
		ID:          u.ID,
		ExternalID:  kit.FromPtr(u.ScimExternalID),
		UserName:    u.Username,
		DisplayName: displayName,
		Name:        kit.NonZeroPtr(name),
		Emails:      emails,
		Active:      new(!u.Disabled),
		Meta: &types.ScimMeta{ //exhaustruct:enforce
			ResourceType: "User",
			Created:      u.CreatedAt.UTC(),
			LastModified: cmp.Or(kit.FromPtr(u.UpdatedAt), u.CreatedAt).UTC(),
			Location:     baseURL + "/Users/" + u.ID,
		},
	}
}

func toGroupResource(g *database.Group, memberIDs []string, baseURL string) types.ScimGroup {
	members := make([]types.ScimGroupMember, len(memberIDs))
	for i, id := range memberIDs {
		members[i] = types.ScimGroupMember{Value: id}
	}
	return types.ScimGroup{ //exhaustruct:enforce
		Schemas:     []string{types.ScimSchemaGroup},
		ID:          g.ID,
		ExternalID:  kit.FromPtr(g.ScimExternalID),
		DisplayName: g.Name,
		Members:     members,
		Meta: &types.ScimMeta{ //exhaustruct:enforce
			ResourceType: "Group",
			Created:      g.CreatedAt.UTC(),
			LastModified: cmp.Or(kit.FromPtr(g.UpdatedAt), g.CreatedAt).UTC(),
			Location:     baseURL + "/Groups/" + g.ID,
		},
	}
}

func nameFromParts(name *types.ScimName) string {
	if name == nil {
		return ""
	}
	return strings.TrimSpace(strings.TrimSpace(name.GivenName) + " " + strings.TrimSpace(name.FamilyName))
}

func fromResource(res types.ScimUser, defaults userDefaults) (database.User, error) {
	if !containsFold(res.Schemas, types.ScimSchemaUser) {
		return database.User{}, newScimError(http.StatusBadRequest, "invalidSyntax", "schemas must include "+types.ScimSchemaUser)
	}
	username := strings.TrimSpace(res.UserName)
	if username == "" {
		return database.User{}, newScimError(http.StatusBadRequest, "invalidValue", "userName is required")
	}
	name := kit.FromPtr(res.Name)
	disabled := defaults.disabled
	if res.Active != nil {
		disabled = !kit.FromPtr(res.Active)
	}
	var email, emailType string
	for _, e := range res.Emails {
		value := strings.TrimSpace(e.Value)
		if value != "" && (email == "" || e.Primary) {
			email, emailType = value, strings.TrimSpace(e.Type)
			if e.Primary {
				break
			}
		}
	}
	return database.User{
		Username:       username,
		DisplayName:    kit.NonZeroPtr(cmp.Or(strings.TrimSpace(res.DisplayName), strings.TrimSpace(name.Formatted), defaults.displayName)),
		Email:          kit.NonZeroPtr(email),
		ScimEmailType:  kit.NonZeroPtr(emailType),
		ScimGivenName:  kit.NonZeroPtr(strings.TrimSpace(name.GivenName)),
		ScimFamilyName: kit.NonZeroPtr(strings.TrimSpace(name.FamilyName)),
		ScimExternalID: new(strings.TrimSpace(res.ExternalID)),
		Disabled:       disabled,
		TimeFormat:     types.TimeFormatAuto,
	}, nil
}

func checkPatch(req types.ScimPatchRequest) error {
	if !containsFold(req.Schemas, types.ScimSchemaPatchOp) {
		return newScimError(http.StatusBadRequest, "invalidSyntax", "schemas must include "+types.ScimSchemaPatchOp)
	}
	if len(req.Operations) == 0 {
		return newScimError(http.StatusBadRequest, "invalidSyntax", "Operations is required")
	}
	for _, op := range req.Operations {
		if !slices.Contains([]string{"add", "replace", "remove"}, strings.ToLower(op.Op)) {
			return newScimError(http.StatusBadRequest, "invalidSyntax", "unsupported patch op "+strconv.Quote(op.Op))
		}
	}
	return nil
}

func applyGroupPatch(res *types.ScimGroup, req types.ScimPatchRequest) error {
	if err := checkPatch(req); err != nil {
		return err
	}
	for _, op := range req.Operations {
		kind := strings.ToLower(op.Op)
		values := map[string]jsontext.Value{}
		switch {
		case op.Path != "":
			values[op.Path] = op.Value
		case kind == "remove":
			return newScimError(http.StatusBadRequest, "noTarget", "remove operations require a path")
		default:
			if err := json.Unmarshal(op.Value, &values); err != nil {
				return newScimError(http.StatusBadRequest, "invalidValue", "a patch value without a path must be an object")
			}
		}
		for path, value := range values {
			if err := patchGroupAttribute(res, kind, path, value); err != nil {
				return err
			}
		}
	}
	return nil
}

func patchGroupAttribute(res *types.ScimGroup, kind, rawPath string, value jsontext.Value) error {
	path := stripSchema(strings.TrimSpace(rawPath))
	invalidValue := newScimError(http.StatusBadRequest, "invalidValue", "invalid value for "+strconv.Quote(rawPath))
	switch attribute := strings.ToLower(path); {
	case slices.Contains([]string{"id", "schemas", "meta"}, attribute):
		return nil
	case attribute == "displayname" && kind != "remove":
		if err := json.Unmarshal(value, &res.DisplayName); err != nil {
			return invalidValue
		}
	case attribute == "externalid" && kind == "remove":
		res.ExternalID = ""
	case attribute == "externalid":
		if err := json.Unmarshal(value, &res.ExternalID); err != nil {
			return invalidValue
		}
	case attribute == "members" && kind == "remove" && len(value) == 0:
		res.Members = nil
	case attribute == "members":
		var members []types.ScimGroupMember
		if err := json.Unmarshal(value, &members, caseInsensitive); err != nil {
			members = make([]types.ScimGroupMember, 1)
			if singleErr := json.Unmarshal(value, &members[0], caseInsensitive); singleErr != nil {
				return invalidValue
			}
		}
		switch kind {
		case "add":
			res.Members = append(res.Members, members...)
		case "replace":
			res.Members = members
		default:
			removed := make(map[types.ScimGroupMember]bool, len(members))
			for _, m := range members {
				removed[m] = true
			}
			res.Members = slices.DeleteFunc(res.Members, func(m types.ScimGroupMember) bool {
				return removed[m]
			})
		}
	default:
		match := memberPathPattern.FindStringSubmatch(path)
		if match == nil || kind != "remove" {
			return newScimError(http.StatusBadRequest, "invalidPath", strconv.Quote(rawPath)+" is not an attribute this service provider supports")
		}
		res.Members = slices.DeleteFunc(res.Members, func(m types.ScimGroupMember) bool {
			return m.Value == match[1]
		})
	}
	return nil
}

// RFC 7644 §3.5.2: operations are applied in memory so any failure persists nothing.
func applyPatch(res *types.ScimUser, req types.ScimPatchRequest) error {
	if err := checkPatch(req); err != nil {
		return err
	}
	for _, op := range req.Operations {
		// Entra ID sends capitalised op names.
		kind := strings.ToLower(op.Op)
		if op.Path == "" {
			if kind == "remove" {
				return newScimError(http.StatusBadRequest, "noTarget", "remove operations require a path")
			}
			var values map[string]jsontext.Value
			if err := json.Unmarshal(op.Value, &values); err != nil {
				return newScimError(http.StatusBadRequest, "invalidValue", "a patch value without a path must be an object")
			}
			var displayName string
			for _, key := range slices.Sorted(maps.Keys(values)) {
				if strings.EqualFold(key, "schemas") || strings.EqualFold(key, "id") && string(values[key]) == strconv.Quote(res.ID) {
					continue
				}
				if err := patchAttribute(res, kind, key, values[key]); err != nil {
					return err
				}
				if strings.EqualFold(stripSchema(strings.TrimSpace(key)), "displayName") {
					displayName = strings.TrimSpace(res.DisplayName)
				}
			}
			res.DisplayName = cmp.Or(displayName, res.DisplayName)
			continue
		}
		if err := patchAttribute(res, kind, op.Path, op.Value); err != nil {
			return err
		}
	}
	return nil
}

func patchAttribute(res *types.ScimUser, kind, rawPath string, value jsontext.Value) error {
	path, err := parsePatchPath(rawPath)
	if err != nil {
		return err
	}
	if path.attribute == "" {
		return nil
	}
	if kind == "remove" {
		return removeValue(res, path)
	}
	if setErr := setValue(res, kind, path, value); setErr != nil {
		if scimErr, ok := errors.AsType[*scimError](setErr); ok {
			return scimErr
		}
		return newScimError(http.StatusBadRequest, "invalidValue", "invalid value for "+strconv.Quote(rawPath))
	}
	return nil
}

func parsePatchPath(raw string) (patchPath, error) {
	raw = strings.TrimSpace(raw)
	if enterprisePath.MatchString(raw) {
		return patchPath{}, nil
	}
	match := pathPattern.FindStringSubmatch(stripSchema(raw))
	if match == nil {
		return patchPath{}, newScimError(http.StatusBadRequest, "invalidPath", "malformed path "+strconv.Quote(raw))
	}
	path := patchPath{raw: raw, attribute: strings.ToLower(match[1]), sub: strings.ToLower(match[3])}
	if match[2] != "" {
		filter := emailFilterPattern.FindStringSubmatch(match[2])
		if filter == nil || !slices.Contains([]string{"emails", "addresses", "phonenumbers", "ims", "photos"}, path.attribute) {
			return patchPath{}, newScimError(http.StatusBadRequest, "invalidPath", "unsupported value filter in path "+strconv.Quote(raw))
		}
		value := filter[2]
		if strings.HasPrefix(value, `"`) {
			if err := json.Unmarshal([]byte(value), &value); err != nil {
				return patchPath{}, newScimError(http.StatusBadRequest, "invalidPath", "invalid string in value filter")
			}
		}
		path.filter = &emailFilter{attribute: strings.ToLower(filter[1]), value: value}
	}
	plain := path.filter == nil && path.sub == ""
	switch {
	case plain && slices.Contains([]string{"title", "nickname", "profileurl", "usertype", "preferredlanguage", "locale", "timezone"}, path.attribute),
		path.attribute == "name" && path.filter == nil && slices.Contains([]string{"middlename", "honorificprefix", "honorificsuffix"}, path.sub),
		slices.Contains([]string{"addresses", "phonenumbers", "ims", "photos"}, path.attribute) && slices.Contains([]string{"", "value", "type", "primary", "display"}, path.sub),
		path.attribute == "addresses" && slices.Contains([]string{"formatted", "streetaddress", "locality", "region", "postalcode", "country"}, path.sub):
		return patchPath{}, nil
	case path.attribute == "id" || path.attribute == "meta":
		return patchPath{}, newScimError(http.StatusBadRequest, "mutability", strconv.Quote(raw)+" is readOnly")
	case slices.Contains([]string{"username", "displayname", "externalid", "active"}, path.attribute) && plain,
		path.attribute == "name" && path.filter == nil && slices.Contains([]string{"", "formatted", "givenname", "familyname"}, path.sub),
		path.attribute == "emails" && slices.Contains([]string{"", "value", "type", "primary"}, path.sub):
		return path, nil
	default:
		return patchPath{}, newScimError(http.StatusBadRequest, "invalidPath", strconv.Quote(raw)+" is not an attribute this service provider supports")
	}
}

func setValue(res *types.ScimUser, kind string, path patchPath, value jsontext.Value) error {
	switch path.attribute {
	case "username":
		return json.Unmarshal(value, &res.UserName)
	case "displayname":
		if res.Name != nil {
			res.Name.Formatted = ""
		}
		return json.Unmarshal(value, &res.DisplayName)
	case "externalid":
		return json.Unmarshal(value, &res.ExternalID)
	case "active":
		active, err := parseBool(value)
		res.Active = &active
		return err
	case "name":
		name := kit.FromPtr(res.Name)
		res.Name = &name
		switch path.sub {
		case "formatted":
			res.DisplayName = ""
			return json.Unmarshal(value, &name.Formatted)
		case "givenname":
			return json.Unmarshal(value, &name.GivenName)
		case "familyname":
			return json.Unmarshal(value, &name.FamilyName)
		default:
			// RFC 7644 §3.5.2.3: sub-attributes missing from the value are left unchanged.
			if err := json.Unmarshal(value, &name, caseInsensitive); err != nil {
				return err
			}
			res.DisplayName = name.Formatted
			return nil
		}
	default:
		return setEmails(res, kind, path, value)
	}
}

func setEmails(res *types.ScimUser, kind string, path patchPath, value jsontext.Value) error {
	if path.filter == nil && path.sub == "" {
		var emails []types.ScimEmail
		if err := json.Unmarshal(value, &emails, caseInsensitive); err != nil {
			return err
		}
		if kind == "add" {
			emails = append(res.Emails, emails...)
		}
		res.Emails = emails
		for i, email := range slices.Backward(emails) {
			if email.Primary {
				setPrimaryEmail(emails, i)
				break
			}
		}
		return nil
	}
	matched := false
	primary := -1
	for i := range res.Emails {
		if path.filter.matches(res.Emails[i]) {
			matched = true
			if err := setEmailField(&res.Emails[i], path.sub, value); err != nil {
				return err
			}
			if res.Emails[i].Primary {
				primary = i
			}
		}
	}
	if matched {
		if primary >= 0 {
			setPrimaryEmail(res.Emails, primary)
		}
		return nil
	}
	if kind == "replace" && path.filter != nil {
		return newScimError(http.StatusBadRequest, "noTarget", "no email matches "+strconv.Quote(path.raw))
	}
	entry := path.filter.newEmail()
	if err := setEmailField(&entry, path.sub, value); err != nil {
		return err
	}
	res.Emails = append(res.Emails, entry)
	if entry.Primary {
		setPrimaryEmail(res.Emails, len(res.Emails)-1)
	}
	return nil
}

func setPrimaryEmail(emails []types.ScimEmail, primary int) {
	for i := range emails {
		emails[i].Primary = i == primary
	}
}

func setEmailField(email *types.ScimEmail, sub string, value jsontext.Value) error {
	switch sub {
	case "value":
		return json.Unmarshal(value, &email.Value)
	case "type":
		return json.Unmarshal(value, &email.Type)
	case "primary":
		primary, err := parseBool(value)
		email.Primary = primary
		return err
	default:
		return json.Unmarshal(value, email, caseInsensitive)
	}
}

func removeValue(res *types.ScimUser, path patchPath) error {
	switch path.attribute {
	case "username":
		return newScimError(http.StatusBadRequest, "mutability", "userName is required and cannot be removed")
	case "active":
		res.Active = nil
	case "displayname":
		if res.Name != nil {
			res.Name.Formatted = ""
		}
		res.DisplayName = ""
	case "externalid":
		res.ExternalID = ""
	case "name":
		if path.sub == "" || path.sub == "formatted" {
			res.DisplayName = ""
		}
		if path.sub == "" || res.Name == nil {
			res.Name = nil
			return nil
		}
		name := *res.Name
		switch path.sub {
		case "formatted":
			name.Formatted = ""
		case "givenname":
			name.GivenName = ""
		default:
			name.FamilyName = ""
		}
		res.Name = &name
	default:
		return removeEmails(res, path)
	}
	return nil
}

func removeEmails(res *types.ScimUser, path patchPath) error {
	if path.filter == nil && path.sub == "" {
		res.Emails = nil
		return nil
	}
	kept := make([]types.ScimEmail, 0, len(res.Emails))
	matched := false
	for _, email := range res.Emails {
		if !path.filter.matches(email) {
			kept = append(kept, email)
			continue
		}
		matched = true
		switch path.sub {
		case "":
			continue
		case "value":
			email.Value = ""
		case "type":
			email.Type = ""
		default:
			email.Primary = false
		}
		kept = append(kept, email)
	}
	if !matched && path.filter != nil {
		return newScimError(http.StatusBadRequest, "noTarget", "no email matches "+strconv.Quote(path.raw))
	}
	res.Emails = kept
	return nil
}

// A nil filter matches every value, which is what a path like `emails.value` selects.
func (f *emailFilter) matches(email types.ScimEmail) bool {
	if f == nil {
		return true
	}
	switch f.attribute {
	case "type":
		return strings.EqualFold(email.Type, f.value)
	case "value":
		return strings.EqualFold(email.Value, f.value)
	default:
		return strconv.FormatBool(email.Primary) == strings.ToLower(f.value)
	}
}

func (f *emailFilter) newEmail() types.ScimEmail {
	if f == nil {
		return types.ScimEmail{}
	}
	switch f.attribute {
	case "type":
		return types.ScimEmail{Type: f.value}
	case "value":
		return types.ScimEmail{Value: f.value}
	default:
		return types.ScimEmail{Primary: strings.EqualFold(f.value, "true")}
	}
}

// Entra ID sends booleans as "True"/"False" strings.
func parseBool(value jsontext.Value) (bool, error) {
	var b bool
	if err := json.Unmarshal(value, &b); err == nil {
		return b, nil
	}
	var text string
	if err := json.Unmarshal(value, &text); err != nil {
		return false, err
	}
	return strconv.ParseBool(text)
}

// RFC 7644 §3.9: id and schemas are always returned.
func project(res any, attributes, excluded []string) (map[string]any, error) {
	raw, err := json.Marshal(res)
	if err != nil {
		return nil, err
	}
	var out map[string]any
	if unmarshalErr := json.Unmarshal(raw, &out); unmarshalErr != nil {
		return nil, unmarshalErr
	}
	for key, value := range out {
		attribute := strings.ToLower(key)
		if attribute == "id" || attribute == "schemas" {
			continue
		}
		if len(attributes) > 0 {
			subs, whole := selects(attributes, attribute)
			switch {
			case whole:
			case len(subs) > 0:
				out[key] = pickSubAttributes(value, subs, true)
			default:
				delete(out, key)
				continue
			}
		}
		if subs, whole := selects(excluded, attribute); whole {
			delete(out, key)
		} else if len(subs) > 0 {
			out[key] = pickSubAttributes(out[key], subs, false)
		}
		if complexValue, ok := out[key].(map[string]any); ok && len(complexValue) == 0 {
			delete(out, key)
		}
	}
	return out, nil
}

func selects(names []string, attribute string) ([]string, bool) {
	var subs []string
	for _, name := range names {
		top, sub, hasSub := strings.Cut(strings.ToLower(stripSchema(name)), ".")
		switch {
		case top != attribute:
		case !hasSub:
			return nil, true
		default:
			subs = append(subs, sub)
		}
	}
	return subs, false
}

func pickSubAttributes(value any, subs []string, keep bool) any {
	switch v := value.(type) {
	case map[string]any:
		out := make(map[string]any, len(v))
		for key, item := range v {
			if slices.Contains(subs, strings.ToLower(key)) == keep {
				out[key] = item
			}
		}
		return out
	case []any:
		out := make([]any, len(v))
		for i, item := range v {
			out[i] = pickSubAttributes(item, subs, keep)
		}
		return out
	default:
		return value
	}
}

func listResponse[T any](resources []T, total, startIndex int) types.ScimListResponse[T] {
	return types.ScimListResponse[T]{ //exhaustruct:enforce
		Schemas:      []string{types.ScimSchemaListResponse},
		TotalResults: total,
		StartIndex:   startIndex,
		ItemsPerPage: len(resources),
		Resources:    resources,
	}
}

func serviceProviderConfig(baseURL string) map[string]any {
	return map[string]any{
		"schemas":        []string{types.ScimSchemaServiceProviderConfig},
		"patch":          map[string]any{"supported": true},
		"bulk":           map[string]any{"supported": false, "maxOperations": 0, "maxPayloadSize": 0},
		"filter":         map[string]any{"supported": true, "maxResults": maxResults},
		"changePassword": map[string]any{"supported": false},
		"sort":           map[string]any{"supported": false},
		"etag":           map[string]any{"supported": false},
		"authenticationSchemes": []map[string]any{{
			"type":        "oauthbearertoken",
			"name":        "OAuth Bearer Token",
			"description": "RFC 6750 bearer token generated under Settings > Authentication > SCIM in Arcane",
			"specUri":     "https://www.rfc-editor.org/info/rfc6750",
			"primary":     true,
		}},
		"meta": map[string]any{"resourceType": "ServiceProviderConfig", "location": baseURL + "/ServiceProviderConfig"},
	}
}

func resourceTypes(baseURL string) []map[string]any {
	out := make([]map[string]any, 0, 2)
	for _, resource := range []struct{ name, description, schema string }{
		{name: "User", description: "User Account", schema: types.ScimSchemaUser},
		{name: "Group", description: "Group", schema: types.ScimSchemaGroup},
	} {
		out = append(out, map[string]any{
			"schemas":     []string{types.ScimSchemaResourceType},
			"id":          resource.name,
			"name":        resource.name,
			"endpoint":    "/" + resource.name + "s",
			"description": resource.description,
			"schema":      resource.schema,
			"meta":        map[string]any{"resourceType": "ResourceType", "location": baseURL + "/ResourceTypes/" + resource.name},
		})
	}
	return out
}

func schemaAttribute(name, kind, description string, overrides map[string]any) map[string]any {
	out := map[string]any{
		"name": name, "type": kind, "description": description, "multiValued": false, "required": false, "caseExact": false,
		"mutability": "readWrite", "returned": "default", "uniqueness": "none",
	}
	maps.Copy(out, overrides)
	return out
}

func groupSchema(baseURL string) map[string]any {
	return map[string]any{
		"schemas":     []string{types.ScimSchemaSchema},
		"id":          types.ScimSchemaGroup,
		"name":        "Group",
		"description": "Group",
		"attributes": []map[string]any{
			schemaAttribute("displayName", "string", "Group name shown in Arcane.", map[string]any{"required": true, "uniqueness": "server"}),
			schemaAttribute("members", "complex", "Users the identity provider placed in the group.", map[string]any{"multiValued": true, "subAttributes": []map[string]any{
				schemaAttribute("value", "string", "ID of the member user.", map[string]any{"mutability": "immutable"}),
			}}),
		},
		"meta": map[string]any{"resourceType": "Schema", "location": baseURL + "/Schemas/" + types.ScimSchemaGroup},
	}
}

// RFC 7643 §3.1: id, externalId and meta are common attributes, so they are not listed in the User schema.
func userSchema(baseURL string) map[string]any {
	return map[string]any{
		"schemas":     []string{types.ScimSchemaSchema},
		"id":          types.ScimSchemaUser,
		"name":        "User",
		"description": "User Account",
		"attributes": []map[string]any{
			schemaAttribute("userName", "string", "Unique identifier used to sign in.", map[string]any{"required": true, "uniqueness": "server"}),
			schemaAttribute("name", "complex", "Components of the user’s name.", map[string]any{"subAttributes": []map[string]any{
				schemaAttribute("formatted", "string", "Full name as displayed by Arcane.", nil),
				schemaAttribute("givenName", "string", "Given name.", nil),
				schemaAttribute("familyName", "string", "Family name.", nil),
			}}),
			schemaAttribute("displayName", "string", "Name shown in Arcane.", nil),
			schemaAttribute("emails", "complex", "Arcane stores the primary email address or the first address if none is primary.", map[string]any{"multiValued": true, "subAttributes": []map[string]any{
				schemaAttribute("value", "string", "Email address.", nil),
				schemaAttribute("type", "string", "Label for the email address.", map[string]any{"canonicalValues": []string{"work", "home", "other"}}),
				schemaAttribute("primary", "boolean", "Whether this is the preferred address.", nil),
			}}),
			schemaAttribute("active", "boolean", "Whether the account is enabled.", nil),
		},
		"meta": map[string]any{"resourceType": "Schema", "location": baseURL + "/Schemas/" + types.ScimSchemaUser},
	}
}
