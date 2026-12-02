package common

import (
	"testing"

	"github.com/stretchr/testify/assert"
)

func TestCompanyAccess(t *testing.T) {
	for _, tc := range []struct {
		name  string
		codes []CompanyResourceCode
		want  []CompanyCapability
	}{
		{"malformed", nil, nil},
		{"empty", []CompanyResourceCode{}, []CompanyCapability{CompanyPersonalRead}},
		{"unknown", []CompanyResourceCode{"another_platform"}, []CompanyCapability{CompanyPersonalRead}},
		{"employee", []CompanyResourceCode{CompanyPlatformAccount}, []CompanyCapability{CompanyPersonalRead}},
		{"admin", []CompanyResourceCode{CompanyPlatformAdmin}, []CompanyCapability{CompanyPersonalRead, CompanyKeyIssue}},
		{"combined", []CompanyResourceCode{CompanyPlatformAdmin, CompanyPlatformAccount, CompanyPlatformAdmin}, []CompanyCapability{CompanyPersonalRead, CompanyKeyIssue}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			assert.Equal(t, tc.want, (CompanySubject{Issuer: CompanyIssuer, Sub: "123", ResourceCodes: tc.codes}).Capabilities())
		})
	}
}
