package company

import (
	"bytes"
	"context"
	"errors"
	"io"
	"net/http"
	"strings"
	"unicode/utf8"

	"github.com/QuantumNous/new-api/common"
)

type EmployeeSearch struct {
	Name     string `json:"name"`
	PageNum  int    `json:"pageNum"`
	PageSize int    `json:"pageSize"`
}

type Employee struct {
	UserID string `json:"userId"`
	Name   string `json:"name"`
}

type EmployeePage struct {
	PageNum  int        `json:"pageNum"`
	PageSize int        `json:"pageSize"`
	Total    int64      `json:"total"`
	Records  []Employee `json:"records"`
}

var ErrInvalidEmployeeSearch = errors.New("invalid employee search")

type DirectoryError struct {
	Cause   error
	TraceID string
}

func (e *DirectoryError) Error() string { return e.Cause.Error() }
func (e *DirectoryError) Unwrap() error { return e.Cause }

func (c *Client) SearchEmployees(ctx context.Context, grant common.CompanyGrant, query EmployeeSearch) (*EmployeePage, error) {
	query.Name = strings.TrimSpace(query.Name)
	if query.Name == "" || utf8.RuneCountInString(query.Name) > 255 || query.PageNum < 1 || query.PageSize < 1 || query.PageSize > 100 {
		return nil, ErrInvalidEmployeeSearch
	}
	if grant.AccessToken == "" {
		return nil, common.CompanySessionInvalid
	}
	body, err := common.Marshal(query)
	if err != nil {
		return nil, common.CompanyAuthUnavailable
	}
	endpoint := strings.TrimSuffix(common.CompanyIssuer, "/oidc") + "/api/v1/identity/users/search"
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, endpoint, bytes.NewReader(body))
	if err != nil {
		return nil, common.CompanyAuthUnavailable
	}
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Accept", "application/json")
	req.Header.Set("Authorization", "Bearer "+grant.AccessToken)
	res, err := c.http.Do(req)
	if err != nil {
		return nil, common.CompanyAuthUnavailable
	}
	defer res.Body.Close()
	raw, err := io.ReadAll(io.LimitReader(res.Body, maxResponseBytes+1))
	if err != nil || len(raw) > maxResponseBytes {
		return nil, common.CompanyAuthUnavailable
	}
	var envelope struct {
		Code    string `json:"code"`
		TraceID string `json:"traceId"`
		Data    *struct {
			PageNum  int        `json:"pageNum"`
			PageSize int        `json:"pageSize"`
			Records  []Employee `json:"records"`
			Total    *int64     `json:"total"`
		} `json:"data"`
	}
	decodeErr := common.Unmarshal(raw, &envelope)
	if res.StatusCode != http.StatusOK || decodeErr != nil || envelope.Code != "SUCCESS" {
		var reason error = common.CompanyAuthUnavailable
		switch res.StatusCode {
		case http.StatusUnauthorized:
			reason = common.CompanySessionInvalid
		case http.StatusForbidden:
			reason = common.CompanyAccessDenied
		case http.StatusUnprocessableEntity:
			reason = ErrInvalidEmployeeSearch
		}
		return nil, &DirectoryError{Cause: reason, TraceID: envelope.TraceID}
	}
	d := envelope.Data
	if d == nil || d.Total == nil || *d.Total < 0 || d.PageNum != query.PageNum || d.PageSize != query.PageSize || d.Records == nil || len(d.Records) > query.PageSize || int64(len(d.Records)) > *d.Total {
		return nil, common.CompanyAuthUnavailable
	}
	for i, row := range d.Records {
		if !decimalID.MatchString(row.UserID) || len(row.UserID) > 256 || strings.TrimSpace(row.Name) == "" {
			return nil, common.CompanyAuthUnavailable
		}
		if i > 0 {
			prev := d.Records[i-1].UserID
			if len(row.UserID) < len(prev) || (len(row.UserID) == len(prev) && row.UserID <= prev) {
				return nil, common.CompanyAuthUnavailable
			}
		}
	}
	return &EmployeePage{PageNum: d.PageNum, PageSize: d.PageSize, Records: d.Records, Total: *d.Total}, nil
}
