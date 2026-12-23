package cli

import (
	"fmt"
	"io"
	"strings"

	"github.com/maxjkfc/maxos/app/importer/usecase/port/in/usecase"
)

// RenderVoid says what is to be taken back and why, and what was done of it.
func RenderVoid(w io.Writer, out usecase.VoidOutput) error {
	var b strings.Builder
	for _, warning := range out.Warnings {
		fmt.Fprintf(&b, "注意：%s\n", warningText(warning))
	}
	if len(out.Stale) > 0 {
		fmt.Fprintf(&b, "已確認的內容與對照不同 %d 筆：\n", len(out.Stale))
		writeStale(&b, out.Stale)
	}
	if len(out.Orphans) > 0 {
		fmt.Fprintf(&b, "匯出裡沒有對應的列、但已確認的交易 %d 筆（列被改過、刪掉，或現在被略過）：\n", len(out.Orphans))
		writeOrphans(&b, out.Orphans)
	}
	if len(out.Before) > 0 {
		fmt.Fprintf(&b, "日期早於這份匯出第一列的交易 %d 筆：\n", len(out.Before))
		writeTransactions(&b, out.Before, "  ", true)
	}
	switch done := out.Voided + out.Discarded; {
	case out.Found == 0:
		fmt.Fprintln(&b, "沒有要作廢的交易。")
	case done == 0:
		fmt.Fprintf(&b, "共 %d 筆，還沒有動任何一筆。作廢不能復原：先備份資料庫，看過上面每一筆，再加上 --yes 執行。\n", out.Found)
	default:
		fmt.Fprintf(&b, "已作廢 %d 筆", out.Voided)
		if out.Discarded > 0 {
			fmt.Fprintf(&b, "，已捨棄草稿 %d 筆", out.Discarded)
		}
		if done < out.Found {
			fmt.Fprintf(&b, "，還有 %d 筆沒有處理；再執行一次會從那裡繼續。\n", out.Found-done)
			break
		}
		fmt.Fprintln(&b, "。接著執行 apply 依現在的對照重記，再逐月 confirm（已確認的不會重複）。")
	}
	return flush(w, &b)
}
