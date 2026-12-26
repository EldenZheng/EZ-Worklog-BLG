package backend

import (
	"encoding/json"
	"fmt"
	"strings"
	"sync"
)

func deprecatedWorklogField(name string) bool {
	return nameHas(name, "worklog", "deprecated")
}

// Remember names from the latest fetch so exported board links use the same
// fields as the totals, without making network requests while drawing links.
var knownWorklogFields sync.Map

func worklogFieldsKey(ref projectRef) string {
	return fmt.Sprintf("%s/%s/%d", ref.OwnerKind, strings.ToLower(ref.Login), ref.Number)
}

func fetchWorklogFields(ref projectRef, root string) ([]field, error) {
	p, err := fetchWorklogProject(ref, root)
	if err != nil {
		return nil, err
	}
	fields := p.Fields.Nodes
	knownWorklogFields.Store(worklogFieldsKey(ref), fields)
	return fields, nil
}

func fetchWorklogProject(ref projectRef, root string) (*project, error) {
	query := `query($login:String!,$number:Int!){owner:OWNER(login:$login){projectV2(number:$number){id number title fields(first:100){nodes{
		... on ProjectV2FieldCommon{id name dataType} ... on ProjectV2SingleSelectField{options{id name}} ` + issueFieldMetadata + `}}}}}`
	out, err := Gh([]string{"api", "graphql", "-f", "query=" + strings.Replace(query, "OWNER", root, 1),
		"-f", "login=" + ref.Login, "-F", fmt.Sprintf("number=%d", ref.Number)})
	if err != nil {
		return nil, err
	}
	var response struct {
		Data struct {
			Owner *struct {
				Project *project `json:"projectV2"`
			} `json:"owner"`
		} `json:"data"`
	}
	if err := json.Unmarshal([]byte(out), &response); err != nil {
		return nil, GhErr("Could not decode project fields: %v", err)
	}
	if response.Data.Owner == nil || response.Data.Owner.Project == nil {
		return nil, GhErr("Could not find project %d for %s.", ref.Number, ref.Login)
	}
	return response.Data.Owner.Project, nil
}

// settingsProject reads the project Settings names for org's issues.
func settingsProject(cfg Config, org string) (*project, error) {
	ref, err := ProjectForIssue(cfg, org)
	if err != nil {
		return nil, err
	}
	p, err := fetchWorklogProject(ref, map[string]string{"orgs": "organization", "users": "user"}[ref.OwnerKind])
	if err != nil {
		return nil, err
	}
	if p.ID == "" {
		return nil, GhErr("Could not read the ID of project %d for %s.", ref.Number, ref.Login)
	}
	return p, nil
}

func worklogFilterForFields(filter string, fields []field, preferDeprecated bool) string {
	for _, spec := range []struct{ token, part string }{
		{"worklog-owner-(blg-xxxx)", "owner"},
		{"worklog-(date)", "date"},
	} {
		f := findField(fields, "worklog", spec.part)
		if preferDeprecated {
			for i := range fields {
				if !fields[i].IsIssueField && deprecatedWorklogField(fields[i].Name) && nameHas(fields[i].Name, spec.part) {
					f = &fields[i]
					break
				}
			}
		}
		if f != nil {
			// GitHub's filter syntax turns spaces in field names into hyphens.
			name := strings.ReplaceAll(strings.ToLower(f.Name), " ", "-")
			filter = strings.ReplaceAll(filter, `"`+spec.token+`":`, `"`+name+`":`)
		}
	}
	return filter
}
