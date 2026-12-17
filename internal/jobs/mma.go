package jobs

import (
	"context"
	"encoding/xml"
	"fmt"
	"io"
	"math"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"time"

	"sangiyo/internal/company"
	"sangiyo/internal/db"
)

// MMAClient fetches official job postings from data.go.kr CyJeongBo/list.
type MMAClient struct {
	URL        string
	APIKey     string
	HTTPClient *http.Client
}

// NewMMAClient constructs a client for the official MMA job postings API.
func NewMMAClient(jobsURL, apiKey string) *MMAClient {
	return &MMAClient{
		URL:    jobsURL,
		APIKey: apiKey,
		HTTPClient: &http.Client{
			Timeout: 20 * time.Second,
		},
	}
}

type xmlMMAJobsResponse struct {
	XMLName xml.Name `xml:"response"`
	Header  struct {
		ResultCode string `xml:"resultCode"`
		ResultMsg  string `xml:"resultMsg"`
	} `xml:"header"`
	Body struct {
		Items struct {
			List []rawMMAJob `xml:"item"`
		} `xml:"items"`
		NumOfRows  int `xml:"numOfRows"`
		PageNo     int `xml:"pageNo"`
		TotalCount int `xml:"totalCount"`
	} `xml:"body"`
}

type rawMMAJob struct {
	PostNo       string `xml:"cygonggoNo"`
	Title        string `xml:"cyjemokNm"`
	CompanyName  string `xml:"eopcheNm"`
	BizRegNo     string `xml:"saeopjaDrno"`
	ServiceType  string `xml:"yowonGbcdNm"`
	IndustryCode string `xml:"eopjongGbcd"`
	IndustryName string `xml:"eopjongGbcdNm"`
	Duty         string `xml:"ddeopmuNm"`
	Location     string `xml:"geunmujy"`
	Experience   string `xml:"gyeongryeokGbcdNm"`
	RankType     string `xml:"yeokjongBrcdNm"`
	Salary       string `xml:"gyjogeonCdNm"`
	Deadline     string `xml:"magamDt"`
	ValidYN      string `xml:"yuhyoYn"`
}

// FetchAll fetches all official MMA postings matching serviceType & industryCode (e.g. "산업기능요원", "11111").
func (c *MMAClient) FetchAll(
	ctx context.Context,
	serviceType, industryCode string,
	companyByBiz map[string]int64,
) ([]db.Job, error) {
	const pageSize = 200
	pageNo := 1
	totalPages := 1
	var out []db.Job

	for {
		if err := ctx.Err(); err != nil {
			return out, err
		}
		page, err := c.fetchPage(ctx, pageNo, pageSize)
		if err != nil {
			return out, fmt.Errorf("fetch MMA jobs page %d: %w", pageNo, err)
		}
		if page.Body.TotalCount > 0 {
			totalPages = int(math.Ceil(float64(page.Body.TotalCount) / float64(pageSize)))
		}

		for _, it := range page.Body.Items.List {
			if strings.EqualFold(strings.TrimSpace(it.ValidYN), "N") {
				continue
			}
			if serviceType != "" && strings.TrimSpace(it.ServiceType) != serviceType {
				continue
			}
			if industryCode != "" && strings.TrimSpace(it.IndustryCode) != industryCode {
				continue
			}

			compName := company.NormalizeName(it.CompanyName)
			exp := strings.TrimSpace(it.Experience)
			if rk := strings.TrimSpace(it.RankType); rk != "" {
				if exp != "" {
					exp += " / " + rk
				} else {
					exp = rk
				}
			}
			desc := strings.TrimSpace(it.Duty)
			if sal := strings.TrimSpace(it.Salary); sal != "" {
				desc = strings.TrimSpace(desc + " | " + sal)
			}

			isJunior, btSignal := Classify(it.Title, exp, desc, "mma")
			postNo := strings.TrimSpace(it.PostNo)
			postURL := "https://work.mma.go.kr/caisBYIS/search/cygonggogeomsaekView.do?cygonggo_no=" + postNo

			out = append(out, db.Job{
				CompanyID:   companyByBiz[strings.TrimSpace(it.BizRegNo)],
				CompanyName: compName,
				Source:      "mma",
				ExternalID:  postNo,
				Title:       strings.TrimSpace(it.Title),
				URL:         postURL,
				Department:  strings.TrimSpace(it.IndustryName),
				Location:    strings.TrimSpace(it.Location),
				Experience:  exp,
				IsJunior:    isJunior,
				BTSignal:    btSignal,
				Deadline:    formatYYYYMMDD(it.Deadline),
				Description: desc,
			})
		}

		if len(page.Body.Items.List) == 0 || pageNo >= totalPages {
			break
		}
		pageNo++
	}

	return out, nil
}

func (c *MMAClient) fetchPage(ctx context.Context, pageNo, numOfRows int) (xmlMMAJobsResponse, error) {
	u, err := url.Parse(c.URL)
	if err != nil {
		return xmlMMAJobsResponse{}, err
	}
	q := u.Query()
	q.Set("serviceKey", c.APIKey)
	q.Set("pageNo", strconv.Itoa(pageNo))
	q.Set("numOfRows", strconv.Itoa(numOfRows))
	u.RawQuery = q.Encode()

	req, err := http.NewRequestWithContext(ctx, http.MethodGet, u.String(), nil)
	if err != nil {
		return xmlMMAJobsResponse{}, err
	}

	resp, err := c.HTTPClient.Do(req)
	if err != nil {
		return xmlMMAJobsResponse{}, fmt.Errorf("request MMA jobs API: %s", strings.ReplaceAll(err.Error(), c.APIKey, "<redacted>"))
	}
	defer resp.Body.Close()

	body, err := io.ReadAll(resp.Body)
	if err != nil {
		return xmlMMAJobsResponse{}, err
	}
	if resp.StatusCode >= 400 {
		return xmlMMAJobsResponse{}, fmt.Errorf("HTTP %d from MMA jobs API", resp.StatusCode)
	}

	var parsed xmlMMAJobsResponse
	if err := xml.Unmarshal(body, &parsed); err != nil {
		return xmlMMAJobsResponse{}, fmt.Errorf("decode MMA jobs XML: %w", err)
	}
	if parsed.Header.ResultCode != "" && parsed.Header.ResultCode != "00" {
		return xmlMMAJobsResponse{}, fmt.Errorf("MMA jobs API error (%s): %s", parsed.Header.ResultCode, parsed.Header.ResultMsg)
	}
	return parsed, nil
}

func formatYYYYMMDD(s string) string {
	s = strings.TrimSpace(s)
	if len(s) == 8 {
		return s[:4] + "-" + s[4:6] + "-" + s[6:8]
	}
	return s
}
