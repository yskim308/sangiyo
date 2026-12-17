package mma

import (
	"context"
	"encoding/xml"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"time"
)

// Client is a pure HTTP client for the data.go.kr MMA Open APIs.
type Client struct {
	CompaniesURL    string
	CompaniesAPIKey string
	HTTPClient      *http.Client
}

// NewClient creates a new MMA API client with sensible defaults.
func NewClient(companiesURL, companiesAPIKey string) *Client {
	return &Client{
		CompaniesURL:    companiesURL,
		CompaniesAPIKey: companiesAPIKey,
		HTTPClient: &http.Client{
			Timeout: 20 * time.Second,
		},
	}
}

// RawCompany represents a single <item> returned by getjjEopChe.
type RawCompany struct {
	Name          string `xml:"eopcheNm"`
	Address       string `xml:"eopcheAddr"`
	IndustryCode  string `xml:"eopjongGbcd"`
	SizeCode      string `xml:"gegyumoCd"`
	Homepage      string `xml:"hmpgAddr"`
	BizRegNo      string `xml:"saeopjaDrno"`
	DesignatedYr  string `xml:"seonjeongYy"`
	Phone         string `xml:"yeonrakcheoNo"`
	RowNum        int    `xml:"rnum"`
}

// CompaniesPage holds one paginated response from getjjEopChe.
type CompaniesPage struct {
	Items      []RawCompany
	PageNo     int
	NumOfRows  int
	TotalCount int
}

type xmlCompaniesResponse struct {
	XMLName xml.Name `xml:"response"`
	Header  struct {
		ResultCode string `xml:"resultCode"`
		ResultMsg  string `xml:"resultMsg"`
	} `xml:"header"`
	Body struct {
		Items struct {
			List []RawCompany `xml:"item"`
		} `xml:"items"`
		NumOfRows  int `xml:"numOfRows"`
		PageNo     int `xml:"pageNo"`
		TotalCount int `xml:"totalCount"`
	} `xml:"body"`
}

type xmlGatewayError struct {
	XMLName xml.Name `xml:"OpenAPI_ServiceResponse"`
	Header  struct {
		ErrMsg           string `xml:"errMsg"`
		ReturnAuthMsg    string `xml:"returnAuthMsg"`
		ReturnReasonCode string `xml:"returnReasonCode"`
	} `xml:"cmmMsgHeader"`
}

// FetchCompaniesPage fetches a single page of designated companies with basic retries.
func (c *Client) FetchCompaniesPage(ctx context.Context, pageNo, numOfRows int) (CompaniesPage, error) {
	if pageNo < 1 {
		pageNo = 1
	}
	if numOfRows < 1 {
		numOfRows = 500
	}

	reqURL, err := c.buildCompaniesURL(pageNo, numOfRows)
	if err != nil {
		return CompaniesPage{}, err
	}

	var lastErr error
	for attempt := 1; attempt <= 3; attempt++ {
		page, err := c.doFetchCompaniesPage(ctx, reqURL)
		if err == nil {
			return page, nil
		}
		lastErr = err
		if ctx.Err() != nil {
			return CompaniesPage{}, ctx.Err()
		}
		select {
		case <-ctx.Done():
			return CompaniesPage{}, ctx.Err()
		case <-time.After(time.Duration(attempt) * 500 * time.Millisecond):
		}
	}

	return CompaniesPage{}, fmt.Errorf("fetch companies page %d failed after retries: %w", pageNo, lastErr)
}

func (c *Client) buildCompaniesURL(pageNo, numOfRows int) (string, error) {
	u, err := url.Parse(c.CompaniesURL)
	if err != nil {
		return "", fmt.Errorf("invalid companies URL %q: %w", c.CompaniesURL, err)
	}
	q := u.Query()
	q.Set("serviceKey", c.CompaniesAPIKey)
	q.Set("pageNo", strconv.Itoa(pageNo))
	q.Set("numOfRows", strconv.Itoa(numOfRows))
	u.RawQuery = q.Encode()
	return u.String(), nil
}

func (c *Client) doFetchCompaniesPage(ctx context.Context, reqURL string) (CompaniesPage, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, reqURL, nil)
	if err != nil {
		return CompaniesPage{}, err
	}

	resp, err := c.HTTPClient.Do(req)
	if err != nil {
		// Redact serviceKey from any *url.Error returned by net/http.
		return CompaniesPage{}, fmt.Errorf("request MMA API: %s", strings.ReplaceAll(err.Error(), c.CompaniesAPIKey, "<redacted>"))
	}
	defer resp.Body.Close()

	body, err := io.ReadAll(resp.Body)
	if err != nil {
		return CompaniesPage{}, err
	}

	if resp.StatusCode >= 400 {
		if gwErr := parseGatewayError(body); gwErr != nil {
			return CompaniesPage{}, gwErr
		}
		return CompaniesPage{}, fmt.Errorf("HTTP %d from MMA API", resp.StatusCode)
	}

	if gwErr := parseGatewayError(body); gwErr != nil {
		return CompaniesPage{}, gwErr
	}

	var parsed xmlCompaniesResponse
	if err := xml.Unmarshal(body, &parsed); err != nil {
		return CompaniesPage{}, fmt.Errorf("decode XML response: %w", err)
	}

	if parsed.Header.ResultCode != "" && parsed.Header.ResultCode != "00" {
		return CompaniesPage{}, fmt.Errorf("MMA API error (%s): %s", parsed.Header.ResultCode, parsed.Header.ResultMsg)
	}

	for i := range parsed.Body.Items.List {
		it := &parsed.Body.Items.List[i]
		it.Name = strings.TrimSpace(it.Name)
		it.Address = strings.TrimSpace(it.Address)
		it.IndustryCode = strings.TrimSpace(it.IndustryCode)
		it.SizeCode = strings.TrimSpace(it.SizeCode)
		it.Homepage = strings.TrimSpace(it.Homepage)
		it.BizRegNo = strings.TrimSpace(it.BizRegNo)
		it.DesignatedYr = strings.TrimSpace(it.DesignatedYr)
		it.Phone = strings.TrimSpace(it.Phone)
	}

	return CompaniesPage{
		Items:      parsed.Body.Items.List,
		PageNo:     parsed.Body.PageNo,
		NumOfRows:  parsed.Body.NumOfRows,
		TotalCount: parsed.Body.TotalCount,
	}, nil
}

func parseGatewayError(body []byte) error {
	var gw xmlGatewayError
	if err := xml.Unmarshal(body, &gw); err == nil && gw.XMLName.Local == "OpenAPI_ServiceResponse" {
		return fmt.Errorf("data.go.kr gateway error (%s / code %s): %s",
			strings.TrimSpace(gw.Header.ErrMsg),
			strings.TrimSpace(gw.Header.ReturnReasonCode),
			strings.TrimSpace(gw.Header.ReturnAuthMsg),
		)
	}
	return nil
}
