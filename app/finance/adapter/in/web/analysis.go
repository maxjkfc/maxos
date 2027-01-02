package web

import (
	"errors"
	"net/http"
	"net/url"
	"slices"
	"strings"
	"time"

	"github.com/google/uuid"

	"github.com/maxjkfc/maxos/app/finance/domain/model"
	"github.com/maxjkfc/maxos/app/finance/usecase/port/in/usecase"
	"github.com/maxjkfc/maxos/pkg/webserver"
)

// The pages that ask a model how a month's spending went, and show what it said. They are
// there only on a site that takes forms and has the use cases, which an app has only when
// it was given a key of the model. What the form sends leaves this machine, and the page
// says so before it is sent.

const (
	analysesHref = "/app/analyses"

	fieldMonth    = "month"
	fieldQuestion = "question"

	// analysisMonths is how many months the form offers, this one first.
	analysisMonths = 12
	// analysisRefresh is how often, in seconds, the page of an analysis that is pending
	// is loaded again.
	analysisRefresh = 5
)

// What the form of an analysis says it was refused for, by the parameter refused.
var analysisRefused = map[string]string{
	"month": "月份要是這裡列出的其中一個。",
	"long":  "想另外問的太長了，最多 500 字。",
	"text":  "想另外問的裡面有不能存的字元。",
	"limit": "今天問的次數已經到上限了，明天再問。",
}

// Why an analysis failed, as the page says it.
var analysisFailures = map[string]string{
	"key":         "模型不收這把金鑰。請確認 MAXOS_ANTHROPIC_API_KEY 設的是還有效的金鑰。",
	"credit":      "API 的額度用完了，或到了設定的花費上限。額度在下一個計費週期會再有；上限在 Claude Console 調整。在那之前再問也不會成功。",
	"busy":        "模型現在太忙，或這個帳號問得太頻繁。過一會兒再問。",
	"empty":       "模型沒有寫出回答，可能是把能寫的長度都用在思考上了。再問一次，或把想問的寫得具體一點。",
	"refused":     "模型拒絕回答這一次。換個問法再問。",
	"interrupted": "等回答的時候程式停了，例如剛好重新啟動，這次沒有結果。再問一次。",
}

// analysisFailedOther is what the page says of a failure it has no sentence for.
const analysisFailedOther = "這次沒有問成，原因在伺服器的 log 裡。"

// analysesView is the page that asks, with what was asked before.
type analysesView struct {
	Months   []choice
	Question string
	Refused  string
	// Left is how many more may be asked for today.
	Left     int
	Analyses []analysisRow
}

// analysisRow is one analysis in the list.
type analysisRow struct {
	Href     string
	Month    string
	Asked    string
	Question string
	// State is what became of it, in a word, and Failed that it failed.
	State  string
	Failed bool
}

func (h *handlers) analyses(r *http.Request) (webserver.Page, error) {
	q := r.URL.Query()
	listed, err := h.p.ListAnalyses.ListAnalyses(r.Context())
	if err != nil {
		return webserver.Page{}, fail(err)
	}
	today := h.today()
	v := analysesView{Left: listed.Left, Refused: analysisRefused[q.Get("refused")]}
	if question := q.Get(fieldQuestion); len(question) <= 4*model.MaxAnalysisQuestion {
		v.Question = question
	}
	this := model.MonthOf(today)
	for i := range analysisMonths {
		month := this.AddDate(0, -i, 0)
		value := webserver.FormatMonth(month)
		v.Months = append(v.Months, choice{Value: value, Label: value, Selected: value == q.Get(fieldMonth)})
	}
	if !slices.ContainsFunc(v.Months, func(c choice) bool { return c.Selected }) {
		v.Months[0].Selected = true
	}
	loc := h.location()
	for _, a := range listed.Analyses {
		row := analysisRow{
			Href: analysesHref + "/" + a.ID.String(), Month: webserver.FormatMonth(a.Month),
			Asked: webserver.FormatMoment(a.RequestedAt, loc), Question: a.Question,
		}
		switch a.Status {
		case string(model.AnalysisDone):
			row.State = "有回答了"
		case string(model.AnalysisFailed):
			row.State, row.Failed = "沒有問成", true
		default:
			row.State = "還在等回答"
		}
		v.Analyses = append(v.Analyses, row)
	}
	return webserver.Page{Name: "analyses", Title: "分析", Nav: navAnalyses, Data: v}, nil
}

// requestAnalysis asks for an analysis of the month of the form and goes on to its page,
// where the answer is waited for. A form that is refused comes back with what it had.
func (h *handlers) requestAnalysis(r *http.Request) (string, error) {
	f := r.PostForm
	back := func(why string) (string, error) {
		values := url.Values{"refused": {why}, fieldMonth: {f.Get(fieldMonth)}}
		if question := f.Get(fieldQuestion); len(question) <= 4*model.MaxAnalysisQuestion {
			values.Set(fieldQuestion, question)
		}
		return link(analysesHref, values), nil
	}
	month, err := time.Parse("2006-01", f.Get(fieldMonth))
	// Only the months that the form offers: what is older is asked of the tools.
	if err != nil || month.Before(model.MonthOf(h.today()).AddDate(0, 1-analysisMonths, 0)) {
		return back("month")
	}
	user, _ := webserver.UserFrom(r.Context())
	out, err := h.p.RequestAnalysis.RequestAnalysis(r.Context(), usecase.RequestAnalysisInput{
		Month: month, Question: f.Get(fieldQuestion), Actor: user.Name,
	})
	switch {
	case errors.Is(err, model.ErrAnalysisMonthToCome), errors.Is(err, model.ErrMonthRequired):
		return back("month")
	case errors.Is(err, model.ErrAnalysisQuestionTooLong):
		return back("long")
	case errors.Is(err, model.ErrTextHasNUL):
		return back("text")
	case errors.Is(err, model.ErrAnalysisLimit):
		return back("limit")
	case err != nil:
		return "", fail(err)
	}
	next := analysesHref + "/" + out.ID.String()
	if out.Already {
		// Nothing new was asked: the page of the one that is waited for says so.
		return link(next, url.Values{"waiting": {"1"}}), nil
	}
	return next, nil
}

// analysisView is the page of one analysis.
type analysisView struct {
	Href  string
	Month string
	// Dashboard and Spending are the pages that have the figures of the month.
	Dashboard, Spending string
	Asked               string
	Question            string
	Pending, Failed     bool
	Refresh             int
	// Instead tells that the form that led here asked nothing new, because this one was
	// still waited for.
	Instead bool
	// Truncated tells that the answer was cut short.
	Truncated bool
	// Failure is why it failed, as a sentence.
	Failure string
	Blocks  []answerBlock
	Model   string
	Input   string
	Output  string
	// Cost is what it cost, as the end of the sentence that says what it took.
	Cost string
	Back string
}

// answerBlock is a part of an answer: a heading, a list, or a paragraph.
type answerBlock struct {
	Heading string
	Items   []string
	Text    string
}

func (h *handlers) analysis(r *http.Request) (webserver.Page, error) {
	id, err := uuid.Parse(r.PathValue("id"))
	if err != nil {
		return webserver.Page{}, webserver.NotFound("找不到這次分析。")
	}
	a, err := h.p.GetAnalysis.GetAnalysis(r.Context(), id)
	if errors.Is(err, model.ErrNotFound) {
		return webserver.Page{}, webserver.NotFound("找不到這次分析。")
	}
	if err != nil {
		return webserver.Page{}, fail(err)
	}
	v := analysisView{
		Href: analysesHref + "/" + a.ID.String(), Month: webserver.FormatMonth(a.Month),
		Dashboard: monthLink(dashboardHref, a.Month), Spending: monthLink("/app/spending", a.Month),
		Asked: webserver.FormatMoment(a.RequestedAt, h.location()), Question: a.Question, Back: analysesHref,
	}
	page := webserver.Page{Name: "analysis", Title: v.Month + " 的支出分析", Nav: navAnalyses}
	switch a.Status {
	case string(model.AnalysisDone):
		v.Blocks, v.Truncated = blocksOf(a.Answer), a.Truncated
		v.Model, v.Input, v.Output = a.Model, countText(a.InputTokens), countText(a.OutputTokens)
		if v.Cost, err = h.costOf(r.Context(), a.ID); err != nil {
			return webserver.Page{}, fail(err)
		}
	case string(model.AnalysisFailed):
		v.Failed = true
		if v.Failure = analysisFailures[a.Failure]; v.Failure == "" {
			v.Failure = analysisFailedOther
		}
	default:
		v.Pending, v.Refresh = true, analysisRefresh
		v.Instead = r.URL.Query().Get("waiting") != ""
		// To the page itself, without what the form that led here added: that is said once.
		page.Refresh, page.RefreshTo = analysisRefresh, v.Href
	}
	page.Data = v
	return page, nil
}

// blocksOf reads an answer as the model was told to write it: paragraphs apart by an empty
// line, a line that begins with "## " as a heading, and lines that begin with "- " as a
// list. A model that marks more than that has the marks of headings, lists and bold taken
// off, and the rest shown as it is: the answer is text, and is never read as HTML.
func blocksOf(answer string) []answerBlock {
	var blocks []answerBlock
	var paragraph []string
	list := false
	flush := func() {
		if len(paragraph) > 0 {
			blocks = append(blocks, answerBlock{Text: strings.Join(paragraph, "\n")})
			paragraph = nil
		}
	}
	for _, line := range strings.Split(strings.ReplaceAll(answer, "\r\n", "\n"), "\n") {
		line = strings.TrimSpace(strings.ReplaceAll(line, "**", ""))
		switch {
		case line == "":
			flush()
			list = false
		case strings.HasPrefix(line, "#"):
			flush()
			list = false
			if heading := strings.TrimSpace(strings.TrimLeft(line, "#")); heading != "" {
				blocks = append(blocks, answerBlock{Heading: heading})
			}
		case strings.HasPrefix(line, "- "), strings.HasPrefix(line, "* "), strings.HasPrefix(line, "• "):
			flush()
			_, item, _ := strings.Cut(line, " ")
			if !list {
				blocks = append(blocks, answerBlock{})
				list = true
			}
			last := &blocks[len(blocks)-1]
			last.Items = append(last.Items, strings.TrimSpace(item))
		default:
			list = false
			paragraph = append(paragraph, line)
		}
	}
	flush()
	return blocks
}
