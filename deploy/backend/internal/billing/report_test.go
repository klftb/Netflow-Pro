package billing

import (
	"bytes"
	"strings"
	"testing"

	"flow-analytics-backend/internal/model"
)

func TestExportCSV_HTML_And_PDF(t *testing.T) {
	rep := &model.BillingReportResponse{
		GeneratedAt:    "2026-12-18 16:00:00",
		Period:         "month",
		StartTime:      "2026-11-18 16:00:00",
		EndTime:        "2026-12-18 16:00:00",
		GroupBy:        "department",
		TotalBytes:     10737418240,
		FormattedTotal: "10.00 GB",
		TotalP95Mbps:   128.45,
		Rows: []model.BillingReportRow{
			{
				Rank:           1,
				GroupKey:       "研发中心 (R&D)",
				Department:     "研发中心",
				Site:           "CQ-IDC",
				SubnetsSummary: "10.40.0.0/16",
				SampleBuckets:  1000,
				TotalBytes:     10737418240,
				FormattedBytes: "10.00 GB",
				AvgMbps:        45.10,
				PeakMbps:       210.50,
				P95Mbps:        128.45,
			},
			{
				Rank:           2,
				GroupKey:       "=CMD('calc')",
				Department:     "安全测试",
				SubnetsSummary: "10.3.255.0/24",
				FormattedBytes: "1.00 GB",
				P95Mbps:        10.00,
			},
		},
	}

	csvBytes, err := ExportCSV(rep)
	if err != nil {
		t.Fatalf("ExportCSV failed: %v", err)
	}
	if !bytes.HasPrefix(csvBytes, []byte{0xEF, 0xBB, 0xBF}) {
		t.Fatal("CSV export missing UTF-8 BOM")
	}
	csvStr := string(csvBytes)
	if !strings.Contains(csvStr, "'=CMD('calc')") {
		t.Fatalf("CSV export did not escape formula injection: %s", csvStr)
	}

	htmlOut := ExportHTML(rep)
	if !strings.Contains(htmlOut, "研发中心 (R&amp;D)") || !strings.Contains(htmlOut, "128.45 Mbps") {
		t.Fatalf("HTML archive missing expected billing metrics: %s", htmlOut)
	}

	pdfBytes := ExportPDF(rep)
	if !bytes.HasPrefix(pdfBytes, []byte("%PDF-1.4")) || !bytes.Contains(pdfBytes, []byte("xref")) || !bytes.Contains(pdfBytes, []byte("%%EOF")) {
		t.Fatalf("generated PDF missing valid PDF 1.4 structure")
	}
	if !bytes.Contains(pdfBytes, []byte("STSong-Light")) {
		t.Fatalf("generated PDF missing CJK CIDFont header")
	}
}
