package web

import (
	"net/http"

	"github.com/maxjkfc/maxos/pkg/webserver"
)

// rewardsView is what the accounts were given in rewards, a year at a time.
type rewardsView struct {
	Years []rewardYearView
}

type rewardYearView struct {
	Year     int
	Total    amountView
	Accounts []rewardRow
}

type rewardRow struct {
	Account string
	Amount  amountView
	Share   string
}

// rewards reads the rewards of every year, and the accounts that name them.
func (h *handlers) rewards(r *http.Request) (webserver.Page, error) {
	ctx := r.Context()
	if _, err := queryOf(r); err != nil {
		return webserver.Page{}, err
	}
	rewards, err := h.p.GetRewards.GetRewards(ctx)
	if err != nil {
		return webserver.Page{}, fail(err)
	}
	names, err := h.loadRefs(ctx, needAccounts)
	if err != nil {
		return webserver.Page{}, fail(err)
	}
	var v rewardsView
	for _, y := range rewards.Years {
		year := rewardYearView{Year: y.Year, Total: names.base(y.Total)}
		for _, a := range y.Accounts {
			year.Accounts = append(year.Accounts, rewardRow{
				Account: names.accountName(a.AccountID), Amount: names.base(a.Amount), Share: webserver.FormatPercent(a.Amount, y.Total),
			})
		}
		v.Years = append(v.Years, year)
	}
	return webserver.Page{Name: "rewards", Title: "回饋", Nav: navRewards, Data: v}, nil
}
