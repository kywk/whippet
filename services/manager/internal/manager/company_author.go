package manager

import (
	"encoding/json"
	"reflect"
	"regexp"
)

type companyAuthorSettings struct {
	ID                 string `json:"id"`
	Harness            string `json:"harness"`
	DomainInstructions string `json:"domainInstructions"`
}

var companyAgentID = regexp.MustCompile(`^[a-zA-Z0-9][a-zA-Z0-9._:-]{0,127}$`)

func (s companyAuthorSettings) valid() bool {
	return companyAgentID.MatchString(s.ID) && boundedAuthorText(s.Harness, 32768, false) && boundedAuthorText(s.DomainInstructions, 32768, false)
}

func sameCompanyAuthor(a, b *AuthorTask) bool {
	aHasCompany := a != nil && a.CompanyAgent != nil
	bHasCompany := b != nil && b.CompanyAgent != nil
	if !aHasCompany || !bHasCompany {
		return aHasCompany == bHasCompany
	}
	if *a.CompanyAgent != *b.CompanyAgent {
		return false
	}
	var aPins, bPins []skillPin
	return json.Unmarshal(a.Skills, &aPins) == nil && json.Unmarshal(b.Skills, &bPins) == nil && reflect.DeepEqual(aPins, bPins)
}
