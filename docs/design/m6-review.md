# M6：月回顧與切換

## 月回顧

`/app/review` 與 MCP 工具 `get_monthly_review`，兩邊的數字來自同一個 use case（`usecase/review`）。它只把別的 use case 的答案放在一起，沒有自己算的數字：

- 存下來的錢：收入加回饋減支出。
- 支出和上個月比，花最多與增加最多的類別各五個。這個月還沒過完時只和同樣的天數比。
- 月底的淨資產與變化，拆成投資、匯率與其他；缺價格時不猜。
- 有預算的領域。
- **還不能信的部分**：這個月還有幾筆草稿、更早的月份還有幾筆（會改變和上個月的比較與淨資產），哪些有餘額的帳戶還沒對過最後一天（月底，或今天）的餘額，與上次對帳是哪天。月初對過帳不算，之後的漏記它看不到。工具要求模型先說這些。

不指定月份時看上個月，因為它才過完。還沒開始的月份拒絕，最多回顧 120 個月。

不自動產生、不寄送：要看的時候打開頁面，或問 AI。

## 投資與淨資產的工具

- `record_trade`：買賣非幣別標的，和其他 `record_*` 走同一個流程，先成為草稿。數量與金額都要使用者說，不從價格推算。用標的付的手續費與收到的標的回饋（例如質押的獎勵），以當天的市價換成台幣，來源同 `m4-net-worth.md`；沒有價格的（不在交易所買賣的基金，或太舊）才要使用者給台幣金額。
- `add_instrument`：新增標的，立刻生效，之後不能改，所以要先跟使用者確認。小數位數固定：加密貨幣 8 位，台股 0 位，其他市場的股票 6 位，其他基金 4 位。代碼已存在時回傳原本的。
- `get_net_worth`、`get_investments`：與網頁同一個 use case。查不到價格的要一起說出來。

## 備份與還原

`make backup` 把正式帳本整個（截圖草稿的原圖除外，那是處理完就刪的）寫成一個檔（預設放 `~/maxos-backups`，只有本人能讀），接著把那個檔還原到旁邊的資料庫，逐列和檔案比對，相符才留下，並印出筆數。所以每次備份都是一次還原演練。`make backup-check FILE=<檔案>` 重驗舊的備份。

檔案沒有加密，也不會自動清掉舊的。**只存在這台電腦的備份擋不住硬碟壞掉，要另外存一份到別的裝置。** 不排程：要自動備份時，用 launchd 或 cron 執行 `make backup`。

還原永遠寫進新的資料庫，不覆蓋既有的：

1. 停掉服務：`docker compose stop maxos`，有在跑手機記帳的容器時也 `make record-down`（它連著同一個資料庫，而且會寫入）。
2. `make restore FILE=<檔案> DB=maxos_restored`，中斷或失敗時不會留下這個資料庫。
3. 核對筆數：`docker compose exec postgres psql -U maxos -d maxos_restored -c 'SELECT status, count(*) FROM fin_transaction GROUP BY status'`，和備份時印出來的一樣。
4. 換名字，壞掉的那份留著：
   `docker compose exec postgres psql -U maxos -d postgres -v ON_ERROR_STOP=1 -c 'ALTER DATABASE maxos RENAME TO maxos_broken' -c 'ALTER DATABASE maxos_restored RENAME TO maxos'`
5. 確認 `.env` 的 `MAXOS_DB_NAME` 是 `maxos`（範例檔寫的是試用的 `maxos_trial`），再 `docker compose up -d`（原本有手機記帳的容器就再 `make record-up`），確認沒問題後再決定要不要刪 `maxos_broken`。

不能只把 `MAXOS_DB_NAME` 改成 `maxos_restored`：`make backup` 與 `make migrate` 固定用 `maxos`，之後的備份會一直備份舊的帳本，而且顯示成功。

新的電腦：取回程式碼，寫好 `.env`（`MAXOS_DB_NAME=maxos`），`make up`（會建出空的 `maxos`），再從第 2 步做起；第 4 步的 `maxos_broken` 是那個空的資料庫，可以刪掉。
