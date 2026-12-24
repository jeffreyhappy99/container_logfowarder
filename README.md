# logfowarder

讀取 containerd 容器的 stdout / stderr，依 queue 使用率套用過濾策略，
再透過 TCP 傳給 Receiver。Receiver 提供 HTTP API，讓 Sender 動態調整傳送速率。

## 第一次執行：在同一台 Linux 主機跑通流程

以下使用 **`log-emitter:latest`**，Reader、Receiver、Docker 和 containerd
都在同一台 Linux 主機執行。若使用 VM，以下指令也全部在該 VM 內執行。
這段先驗證「容器輸出 → Reader → 策略 → Queue → Sender → Receiver」；
完成後再看後面的策略與效能實驗設定。

### 1. 確認環境並下載專案

先安裝以下工具：

| 工具 | 用途與需求 |
| --- | --- |
| Go | **1.26.3 以上**，依兩個 `go.mod` 的版本要求 |
| containerd、ctr、runc | 使用 containerd 2.x、runtime v2；需要可用的 containerd daemon |
| Docker | 建置測試 image，再匯入上述 containerd |
| Git、sudo | 下載專案，以及操作主機設定和 containerd |
| Python 3 | 只有後面的檔案重播工具需要，基本驗證不需要 |

以下以 systemd 管理的 rootful Docker／containerd 為例。先啟動服務並確認版本：

```bash
sudo systemctl start containerd docker
go version
sudo ctr version
sudo docker version
```

`go version` 必須至少為 `go1.26.3`；`ctr version` 和 `docker version`
都應能顯示 Server 資訊。需要能下載 Go module 和 `alpine:3.20` image。

```bash
git clone https://github.com/jeffreyhappy99/container_logfowarder.git
cd container_logfowarder
```

除非另外註明，以下指令都從這個專案根目錄執行。

### 2. 編譯 Reader 與 Receiver

```bash
mkdir -p bin
(cd logfowarder && go build -o ../bin/logreader .)
(cd logreceiver && go build -o ../bin/logreceiver .)
```

Reader 是由 containerd 啟動的 binary logger，必須在 containerd 所在的
Linux 主機上可執行；第一次驗證請直接在同一台主機編譯。

### 3. 建立 Reader 設定與測試輸入檔

範例設定已指向本機 Receiver：TCP `127.0.0.1:9000`，
rate API `http://127.0.0.1:8080/log-rate`。
先建立設定，再啟動容器；Reader 找不到設定檔時會啟動失敗。

```bash
sudo mkdir -p /etc/logreader
sudo cp -i logfowarder/config.example.json /etc/logreader/config.json
mkdir -p /tmp/logreader-test
touch /tmp/logreader-test/app.log
```

若提示設定檔已存在，請先確認內容再決定是否覆蓋；選擇保留既有設定時，
請確認其中的 `sender.address` 和 `rate_api.url` 是上述本機位址。
`touch` 會保留既有輸入，容器啟動時也會讀取檔案中原有的內容。

**`app.log` 的內容需要自己提供。** 上面的 `touch` 只會建立檔案，
不會產生測試 log；`log-emitter` 只負責讀取檔案並轉送到 stdout。
第一次執行可先保持空檔，等 Reader 與 Receiver 啟動後，依第 7 步寫入
一筆示範訊息或追加自己的 log 檔。沒有寫入內容，就不會有應用程式 log 可轉送；
容器啟動時印出的 `streaming mounted ...` 只是工具本身的提示訊息。

### 4. 啟動 Receiver（終端 A）

在專案根目錄執行，保持這個終端開啟，後續收到的原始 log 會印在這裡：

```bash
./bin/logreceiver -addr 127.0.0.1:9000 -rate-addr 127.0.0.1:8080
```

Receiver binary 啟動後會等待 TCP log，並同時提供 rate API，
由 Reader 自動 polling。沒有輸入 log 時，終端可能暫時沒有任何輸出。
若程序直接結束，先查看終端 A 的錯誤訊息；保持 Receiver 執行，再進行下一步。
最後以第 7 步的實際接收結果確認連線成功。

### 5. 建置並匯入測試 image（終端 B）

另開終端 B，進入專案根目錄後執行：

```bash
sudo docker build -t log-emitter:latest ./test-log-emitter
sudo docker save log-emitter:latest | sudo ctr --namespace default images import -
sudo ctr --namespace default images tag --local --force docker.io/library/log-emitter:latest log-emitter:latest
sudo ctr --namespace default images ls
```

Docker image 匯入後會使用完整名稱 `docker.io/library/log-emitter:latest`；
上面的 tag 指令另外建立 `log-emitter:latest`，供下一步直接使用。
確認清單包含 `log-emitter:latest`。後續 `ctr` 指令都使用相同的 `default`
namespace；只有 Docker build 成功，還不代表 containerd 已經有這個 image。

### 6. 啟動測試容器（終端 B）

在專案根目錄執行，透過 `pwd` 取得實際 binary 路徑：

```bash
LOGREADER_BIN="$(pwd)/bin/logreader"
sudo ctr --namespace default run --rm \
  --log-uri "binary://$LOGREADER_BIN" \
  --mount type=bind,src=/tmp/logreader-test/app.log,dst=/logs/app.log,options=rbind:ro \
  log-emitter:latest \
  log-emitter-test
```

這個指令會持續執行，保持終端 B 開啟。容器會追蹤掛載的 `app.log`，
把內容寫到 stdout，並由 containerd 交給 Reader。
Reader 在主機上執行，所以設定中的 `127.0.0.1` 指向主機上的 Receiver。
Reader binary 需要 containerd 傳入的 stdout／stderr 檔案描述符，
因此使用上面的 `--log-uri` 啟動；Receiver 則直接執行第 4 步的 binary。

### 7. 自行放入 log 並確認結果（終端 C）

另開終端 C，產生目前 UTC 時間的測試 log，避免用固定舊日期觸發 TTL：

```bash
printf '[%s] [error] hello from host log\n' \
  "$(LC_ALL=C date -u '+%a %b %d %H:%M:%S %Y')" \
  >> /tmp/logreader-test/app.log
```

等待幾秒後，**終端 A** 應收到以下格式的原始 log，時間以實際執行為準：

```text
[Wed Dec 23 13:00:00 2026] [error] hello from host log
```

Reader 的解析、策略決策和 queue 使用率寫在主機檔案中，可在終端 C 查看：

```bash
sudo tail -n 20 /tmp/logreader-output.log
```

測試訊息應有 `accepted=true`、`queued=true` 和 `message=hello from host log`。
這代表 Reader 已接受並放入 queue；**終端 A 收到原始 log 才代表整條流程跑通**。
執行超過一個 polling 間隔後，診斷檔也應出現 `sender_rate_applied`。
診斷檔會在每次 Reader 啟動時清空，這個範例請一次只跑一個測試容器。

**使用自己的 log 檔：** 確認示範訊息成功後，把下方的 `/path/to/your.log`
換成你實際準備的來源檔路徑，再將內容追加到 `app.log`：

```bash
cat /path/to/your.log >> /tmp/logreader-test/app.log
```

來源檔必須與 `app.log` 是不同檔案，每筆 log 以換行結尾。
容器會自動讀取追加內容，不需要重新 build image。
執行期間請持續追加到同一個 `app.log`，不要用另一個檔案替換它。
如果來源含舊時間戳，queue 使用率升高、啟用 TTL 時可能被過濾；
需要更新時間戳或控制輸入速率時，可使用後面的「控制 log 輸入速率（檔案重播）」。
自己的來源檔也需留意下方「輸入 log 格式」的解析規則，避免實際等級或時間
沒有被識別，影響策略判斷。

### 停止與常見問題

在終端 C 停止測試容器，終端 B 的 `ctr run --rm` 會結束並清理容器；
接著在終端 A 按 Ctrl+C 停止 Receiver：

```bash
sudo ctr --namespace default tasks kill --signal SIGTERM log-emitter-test
```

| 狀況 | 檢查方式 |
| --- | --- |
| Go 版本錯誤 | 執行 `go version`，升級到 1.26.3 以上後重新編譯 |
| image not found | 確認已匯入、建立 `log-emitter:latest` tag，且使用 `default` namespace |
| Reader 啟動失敗 | 確認 binary 絕對路徑可執行，且 `/etc/logreader/config.json` 存在並可讀 |
| `address already in use` | 9000 或 8080 已被占用；停止舊 Receiver，或同步修改 Receiver 與 Reader 設定 |
| 沒有應用程式 log | `touch` 不會產生內容；依第 7 步自行寫入訊息或追加來源檔 |
| queue 有資料但 Receiver 沒收到 | 確認 `sender.address` 為 `127.0.0.1:9000`，且 Receiver 仍在執行 |
| container ID 已存在 | 用 `sudo ctr --namespace default tasks ls` 檢查上一輪；先停止舊測試容器再重跑 |

## 輸入 log 格式

`app.log` 每行是一筆 log。Reader 會解析以下格式的時間、等級與訊息：

```text
[Wed Dec 23 13:00:00 2026] [error] database connection failed
```

時間格式為 `Mon Jan 02 15:04:05 2006`，使用英文星期與月份；沒有時區欄位，
Reader 會解讀為 UTC。等級會轉為小寫並正規化，例如 `ERROR` 轉為 `error`、
`warning` 轉為 `warn`；無法識別的等級會使用 `info`。

**若整行結構或時間格式無法解析**，Reader 會保留整行作為 message，
以讀取當下的時間及 `info` 等級交給策略引擎，不會只因解析失敗就直接丟棄。
純文字、只有 `[error] 訊息` 的資料，以及一般 JSON log 都會走這個處理方式；
目前不會自動擷取 JSON 的 `level`、`timestamp` 或 `message` 欄位。

| 輸入情況 | 對策略的影響 |
| --- | --- |
| 格式與時間解析成功 | 等級過濾與 TTL 使用來源中的等級、UTC 時間 |
| 結構或時間解析失敗 | 等級過濾使用 `info`，TTL 使用讀取當下的時間；來源即使寫著 ERROR，也可能被當成 `info` 過濾 |

去重會使用解析後的 message。若該筆通過策略並成功入 queue，Sender 仍會
傳送原始整行內容，解析用的欄位不會改寫原始 log。

## 架構圖與實際使用的檔案

目前主程式的資料流是：

```text
containerd stdout / stderr
  → logreader.go + logentry.go
  → strategy.go（依 monitor.go 提供的 queue 使用率選策略）
  → queue.go
  → sender.go（TCP）
  → logreceiver/receiver.go

logreceiver/ratelimiter.go → HTTP rate API → logfowarder/api.go → sender.go
/etc/logreader/config.json → config.go → 啟動時的 policy 與 sender 設定
```

| 圖中的元件 | 對應檔案 | 目前實作 |
| --- | --- | --- |
| Container / containerd | 外部 containerd；`test-log-emitter/` 可提供測試容器 | 經由 runtime v2 binary logger 傳入 stdout / stderr |
| Log Reader | `logfowarder/logreader.go`、`logfowarder/logentry.go` | 程式入口、讀取兩個 stream，解析時間、等級與訊息 |
| Strategy Engine | `logfowarder/strategy.go` | 全部接收、訊息去重、依等級丟棄、TTL、token 向量相似度去重 |
| Local Queue | `logfowarder/queue.go` | 記憶體 FIFO；入口目前固定容量為 1,000 筆，沒有磁碟持久化 |
| Queue Monitor | `logfowarder/monitor.go` | Reader 每讀一筆就取得 queue 長度與使用率，交給策略引擎 |
| Sender | `logfowarder/sender.go` | TCP 傳送、速率控制、失敗後重連與重試 |
| Processing Capacity / Recommended Rate | `logreceiver/ratelimiter.go`、`logfowarder/api.go` | 接收端估算建議速率，Sender 定期透過 HTTP 讀取並套用 |
| Log Receiver Server | `logreceiver/receiver.go` | 接收 TCP log 並輸出 |
| Startup Policy | `logfowarder/config.go`、`logfowarder/config.example.json` | 啟動時讀取本機 `/etc/logreader/config.json` 的 `policy` |

圖片中的 **Policy Server 尚未實作**，目前沒有從遠端取得啟動 policy。
`api.go` 只讀取傳送速率。圖片提到的 **sampling 尚未實作**。
語意去重目前使用本機 token 向量與 cosine similarity，沒有呼叫 Ollama。

### GitHub 建議保留範圍

- **主程式**：`logfowarder/` 與 `logreceiver/` 的所有 `.go`、對應
  `*_test.go`、`go.mod` 與既有 `go.sum`，以及根目錄的 `README.md`、`.gitignore`。
- **啟動設定範例**：`logfowarder/config.example.json`。正式設定放在
  `/etc/logreader/config.json`，依部署環境修改。
- **重現 containerd 測試**：`test-log-emitter/Dockerfile`、`entrypoint.sh`、
  `replay_logs.py`、`test_replay_logs.py`；這些是測試工具，主程式不依賴它們。
- **額外 policy 範例**：`logfowarder/policy.example.json` 可作參考；
  現有入口不會自動讀它，實際讀的是完整 config 裡的 `policy` 欄位。
- **實驗報告**：`reports/` 可挑選有說明價值的摘要保留，執行主程式不需要。

`logreceiver/metrics.go` 與 `logreceiver/processing_delay.go` 雖然提供量測及
模擬功能，現有 `receiver.go` 已引用其型別與函式，**必須和接收端一起提交**；
即使沒有開啟量測或模擬參數，省略這兩個檔案仍會導致編譯失敗。

編譯後的 `bin/`、Python cache、`*-received.log`、`*-input-stats.jsonl`、
`*-stats.jsonl`、`*-completions.jsonl`、k6 metrics JSON 與 comparison result
屬於產出資料，已加入 `.gitignore`。主程式的範例 JSON 仍會保留。
`k6test/` 與 `ollama-monitor/` 不納入 GitHub 專案；本機可保留作為獨立實驗工具，
這兩個目錄也已加入 `.gitignore`。更新既有 repository 時，使用
`git rm --cached` 取消 Ollama 工具與 comparison result 的追蹤，再正常提交與推送；
不必刪除 repository 或改寫歷史，本機檔案也會保留。

## Reader config

reader 啟動時會讀取固定路徑的設定檔：

```text
/etc/logreader/config.json
```

使用者在這份 JSON 裡設定 sender address、初始 rate、policy，以及可選的
runtime rate API。

可以先用專案內的範例檔建立正式設定檔：

```bash
sudo mkdir -p /etc/logreader
sudo cp logfowarder/config.example.json /etc/logreader/config.json
sudo vim /etc/logreader/config.json
```

範例預設為本機 Receiver；跨主機部署時，把 `sender.address` 和 `rate_api.url`
都改成 Reader 主機可連到的 Receiver 位址，並確認 TCP／HTTP port 可連線。
如果不需要動態 rate API，可以把 `rate_api.url` 留空：

```json
"rate_api": {
  "url": "",
  "poll_interval": "5s"
}
```

Reader 是由 containerd 在主機上啟動，設定檔必須放在該主機的固定路徑，
不需要掛進 `log-emitter` 容器。修改設定後需重啟測試容器，才會建立新的
Reader 並重新讀取設定；只有傳送速率會在執行中透過 API 更新。

範例可以看 [config.example.json](logfowarder/config.example.json)：

```json
{
  "sender": {
    "address": "127.0.0.1:9000",
    "rate_per_second": 250
  },
  "policy": {
    "ranges": [
      {
        "min_usage": 0,
        "max_usage": 0.6,
        "strategies": ["accept_all"]
      },
      {
        "min_usage": 0.6,
        "max_usage": 0.8,
        "strategies": ["deduplicate"]
      },
      {
        "min_usage": 0.8,
        "max_usage": 1.1,
        "strategies": ["drop_by_level", "ttl", "semantic_duplicate"]
      }
    ],
    "drop_levels": ["debug", "info"],
    "ttl": "5m",
    "duplicate_window": "10m",
    "semantic_similarity_threshold": 0.92,
    "semantic_history_size": 100
  },
  "rate_api": {
    "url": "http://127.0.0.1:8080/log-rate",
    "poll_interval": "5s"
  }
}
```

`rate_api` 是可選的；沒有設定 `url` 時，sender 只使用 config 裡的初始
`sender.rate_per_second`。

## Strategy policy

`strategy.go` 支援五種策略：

- `accept_all`：全部接收。
- `deduplicate`：在 duplicate window 內，解析後 message 相同的 log 不進 queue。
- `drop_by_level`：依照 log level 丟棄，預設丟 `debug` 和 `info`。
- `semantic_duplicate`：用 cosine similarity 判斷語意相似後丟棄。現在先用 token vector，之後可以替換成 sentence embedding。
- `ttl`：判斷 log timestamp 是否超過 TTL，太舊就不進 queue。

沒有設定 policy 欄位時，預設策略是：

- queue usage `< 50%`：`accept_all`
- queue usage `50% - 70%`：`deduplicate`
- queue usage `>= 70%`：`drop_by_level`、`ttl`、`semantic_duplicate`

每段範圍以 `min_usage <= usage < max_usage` 判斷，`1.0` 代表 queue 使用率
100%。最後一段的 `max_usage` 使用 `1.1`，讓 queue 恰好滿載時仍套用該段策略。
若沒有任何範圍匹配，程式會回退為 `accept_all`；queue 已滿時，通過策略的
log 仍可能因為無法入 queue 而出現 `queued=false`。

## Sender（TCP socket）

設定 receiver address 後，sender 會依 FIFO 從 queue 送出 log。每筆原始 log
以換行字元 `\n` 分隔，並透過同一條 TCP 長連線依序送出。連線或寫入失敗會以
exponential backoff 重新連線並重試。receiver 由 config 裡的 `sender.address`
指定，初始速率由 `sender.rate_per_second` 指定。

如果只想讓 rate 由客戶端動態調整，可以讓 reader 定期向 rate API 取得最新速率：

API 使用 `GET`，只需要回傳 `rate_per_second`：

```json
{
  "rate_per_second": 500
}
```

`rate_api.url` 只控制執行中的傳送速率；receiver 和 policy 仍以啟動時讀到的
config JSON 為準。
如果 rate API 暫時失敗或回傳非正整數，sender 會沿用上一個有效速率。

socket stream 範例：

```text
[Sun Dec 04 04:51:18 2005] [error] connection failed
```

## Receiver（TCP socket）

`logreceiver` 會開一個 TCP listener，接收 sender 送來的 log，依照換行字元
逐行印到 stdout，並依據最近處理速度提供 rate API 給 sender polling。

```bash
cd logreceiver
go run . -addr :9000 -rate-addr :8080
```

如果 receiver 跑在本機，reader config 可以這樣設定 sender：

```json
"sender": {
  "address": "127.0.0.1:9000",
  "rate_per_second": 250
},
"rate_api": {
  "url": "http://127.0.0.1:8080/log-rate",
  "poll_interval": "5s"
}
```

receiver 端會印出 sender 傳來的原始 log：

```text
[Sun Dec 04 04:51:18 2005] [error] connection failed
```

rate API 使用和 sender `api.go` 相同的格式：

```json
{
  "rate_per_second": 250
}
```

receiver 每處理一筆 log 會記錄一次，預設每 `5s` 重新估算一次建議 rate。可以用
`-rate-window`、`-initial-rate`、`-min-rate`、`-max-rate` 調整：

```bash
go run . -addr :9000 -rate-addr :8080 -rate-window 5s -initial-rate 250 -min-rate 1 -max-rate 10000
```

### 動態 rate 試探升速

Receiver 預設每 5 秒觀察完成速率，使用以下基本試探規則：

- 連續兩個觀察窗口都有完成資料，且忙碌比例都低於 40%，增加約 50%。
- 連續兩個窗口都有完成資料、忙碌比例都低於 70%，但其中至少一個達到 40%，增加約 20%。
- 升速增量使用整數向下取整、至少增加 1，且不超過 `-max-rate`。
- 處理忙碌比例高於 90%，且完成速率非零並低於目前 rate 的 80%，依完成速率降速。
- 其他情況（包含沒有完成任何 log）維持 rate，並重置連續達標次數。
- 每次 rate 改變後，預設有 10 秒等待期；這段期間的樣本不參與升降速判斷，之後重新累積達標窗口。
- rate 始終限制在 `-min-rate` 與 `-max-rate` 之間。

可用 `-rate-cooldown 10s` 調整等待期。建議至少涵蓋 Sender 的 API polling
間隔加上一個 Receiver 觀察窗口；若 Sender 每 5 秒 polling、Receiver 每 5 秒
取樣，可先使用預設的 10 秒。等待期內也不會降速，因此等待時間過長會延後過載反應。

忙碌比例是觀察窗口內持有共用輸出鎖進行處理的時間比例，包含模擬延遲和輸出
寫入時間，不含等待輸出鎖或等待新資料的時間。跨窗口的處理會分段計入，尚未
完成的慢寫入也會反映忙碌比例。API 額外回傳 `busy_ratio`（0～1），表示最近
窗口的比例，初始值為 0；Sender 仍只需讀取 `rate_per_second`。

此版本不再以完成量達到設定 rate 的 90% 作為升速門檻，避免發送排程成本
使低負載的 Receiver 無法升速。它尚未取得 Sender backlog，持續少量輸入時
仍可能逐步提高配額到上限；升速不表示實際流量一定增加。完全卡住且沒有完成
資料時仍維持 rate，未加入停送機制。忙碌比例也不代表 CPU 使用率。
它適合先用單一 Sender、持續供給資料的「正常 → 變慢 → 恢復」實驗驗證。
目前 API 回傳的是 Receiver 的整體建議 rate，沒有多 Sender 的配額分配機制。

### 模擬 Receiver 處理能力變化

在 `logreceiver` 目錄執行：

```bash
go run . -addr :9000 -rate-addr :8080 \
  -processing-delay-schedule "0s:3ms,60s:10ms,180s:3ms"
```

時間從 TCP listener 啟動成功開始計算：前 60 秒每筆額外等待 3 ms，第 60 秒起
改成 10 ms，第 180 秒起恢復 3 ms，最後一段持續到程式停止。
每筆在取得共用輸出鎖後決定延遲，因此多條連線共享處理能力；已開始處理的那筆
沿用原本延遲。完成計數和 ACK 都在等待及輸出成功後才發生。
理論上限約為 333 → 100 → 333 筆／秒，實際還受輸出成本與排程影響。
Ctrl+C 可以取消模擬等待。

省略參數時不增加延遲。格式為 `起始時間:每筆延遲`，以逗號分隔，第一段必須
從 `0s` 開始，時間必須嚴格遞增，延遲不可為負；`0s` 延遲表示停止額外等待。
格式錯誤會在啟動 listener 前直接報錯退出。

固定與動態 rate 的對照組都使用同一份 schedule，組間重啟 Receiver。
Sender 應在 Receiver 啟動後盡快開始；以 Receiver 啟動時間對齊階段，不能把
Sender 啟動時間直接當成 schedule 的起點。建議跑 360 秒以上以觀察恢復階段，
並記錄實際完成速率、延遲和未完成量，而非只看設定 rate。

### Receiver 效能紀錄（A／D 實驗）

可選擇開啟每秒統計與逐筆完成紀錄；省略參數時不寫效能紀錄。
從 `logreceiver` 目錄執行，每輪使用新的檔名（既有檔案會拒絕覆寫）：

```bash
go run . -addr :9000 -rate-addr :8080 \
  -processing-delay-schedule "0s:3ms,60s:10ms,180s:3ms" \
  -metrics-file A-stats.jsonl \
  -completion-file A-completions.jsonl \
  -metrics-interval 1s > A-received.log
```

D 組使用相同參數並把檔名改為 `D-stats.jsonl`、`D-completions.jsonl`、
`D-received.log`。A／D 的固定／動態速率與過濾設定在 forwarder 端切換，
不是由這些紀錄檔名控制。兩組都應開啟相同紀錄選項、使用相同輸出儲存裝置。
父目錄必須已存在。兩個紀錄選項可以分開使用。

每個 `receiver_stats` JSONL 包含：

| 欄位 | 定義 |
| --- | --- |
| `time` | 採樣時間，UTC RFC3339 奈秒精度 |
| `elapsed_seconds` | 從 TCP listener 啟動起經過的秒數，使用單調時鐘 |
| `window_seconds` | 本次統計窗口的實際秒數 |
| `completed_count` | 本窗口成功輸出的筆數 |
| `completed_total` | 本次 Receiver 執行累積成功輸出的筆數 |
| `completion_rate_per_second` | `completed_count / window_seconds`，不是建議 rate |
| `rate_per_second` | 目前建議的 Sender 速率 |
| `busy_ratio` | 速率控制器最近一次取樣的忙碌比例，不是 CPU 使用率 |
| `final` | 是否為停止時的最後統計 |

統計計數獨立於速率控制器，不會消耗其計數或改變取樣頻率。
`busy_ratio` 仍按照 `-rate-window` 更新（預設 5 秒），不是每秒窗口的忙碌比例。
空閒時也會輸出零完成量的窗口。Ctrl+C／SIGTERM 正常停止時，會等待連線處理函式
結束，再輸出 `final:true` 的最後窗口；停止不代表 TCP 緩衝內資料已全部排空。
強制終止或紀錄寫入失敗時，不保證有最後窗口。紀錄寫入失敗會回報錯誤並停止服務，
不會把不完整的量測當成成功執行。

每個 `completion` JSONL 包含 `completed_at`（UTC 完成時間）、`elapsed_seconds`、
`completion_index`（本次執行從 1 起算的完成序號）與完整 `raw`。
僅在原始輸出寫入成功後記錄；失敗或取消處理不算完成。
如果輸入是 JSON 物件，也會擷取可選的字串 `run_id`、`log_id`、`event_id`，
以及整數 `sequence`。例如：

```json
{"run_id":"A-1","sequence":1,"event_id":"fault-7","message":"database timeout"}
```

一般純文字 log 仍可使用，但不會自動產生可與來源對照的識別碼；
`completion_index` 只是接收端的完成順序，不能當成來源 log ID。
Receiver 不去重，因此重送的相同 ID 會再次計數；唯一送達數需要事後依來源 ID 核對。
目前 Forwarder 不會自動將 JSON metadata 排除於去重比對之外，整體架構的去重實驗
仍需另外設計來源識別碼的傳遞方式，避免 ID 改變 message 相似度。

逐筆檔案可與產生端紀錄合併，計算端到端延遲、重要事件覆蓋率及未完成量；
Receiver 本身尚不計算這些指標或 CPU／RSS。跨主機以 `completed_at` 計算延遲需校時，
不能直接相減兩個程序的 `elapsed_seconds`。
「完成」指原始輸出的 Write 成功，不代表 fsync 或下游永久保存。
紀錄採同步寫入、不逐筆 fsync；額外 I/O 會影響處理能力，並包含在持有輸出鎖的忙碌時間中。
`completed_at` 在原始輸出成功後、完成紀錄寫入前取得；測試訊息的 ACK 會在完成紀錄寫入後回傳。

### 控制 log 輸入速率（檔案重播）

`test-log-emitter/replay_logs.py` 使用 Python 3 標準函式庫，將你準備的來源檔
按指定速率追加到 `app.log`，讓現有 container 的 `tail -f` 持續讀取。
不需要改成 HTTP emitter，也不需要重新 build image。

先停止上一輪測試 container，將原始資料備份到獨立的 `source.log`（只備份一次，
不要把空的 `app.log` 蓋到來源檔），再清空這輪輸入檔：

```bash
# 只有尚未備份時才執行；-n 避免覆蓋既有來源。
cp -n /tmp/logreader-test/app.log /tmp/logreader-test/source.log
truncate -s 0 /tmp/logreader-test/app.log
```

接著先啟動 receiver，再啟動掛載 `app.log` 的測試 container，最後從專案根目錄執行：

```bash
python3 test-log-emitter/replay_logs.py \
  --source /tmp/logreader-test/source.log \
  --output /tmp/logreader-test/app.log \
  --rate 200 \
  --duration 120 \
  2> A-input-stats.jsonl
```

- `--rate`：目標每秒筆數，預設 200；是輸入產生速率，不是 Sender rate。
- `--duration`：最長執行秒數；省略就將來源檔完整輸出一遍，Ctrl+C／SIGTERM 可提前停止。
- 來源檔只重播一輪，讀完即停止，不會從頭循環；設定 duration 時，時間到或讀完就停止。
  `--once` 保留相容，無須額外指定。
- `--timestamp now`（預設）：來源可直接寫 `[等級] 訊息`，也支援 `[時間] [等級] 訊息`；
  保留等級與訊息，每次寫入時加上或更新成目前 parser 支援的英文 UTC 時間，等級轉成小寫。
  例如來源只需寫 `[error] Failed to connect to database`，輸出為
  `[Sat Oct 03 16:17:08 2026] [error] Failed to connect to database`（時間以每次寫入當下為準）。
  例如 `[2026-10-03 22:06:39.000] [ERROR] database failed` 會變成
  `[Sat Oct 03 14:19:40 2026] [error] database failed`（時間以執行當下為準）。
  無此結構的純文字會包成目前時間的 `info`；JSON 不會自動擷取 level。
- `--timestamp preserve`：逐行保留原文，適合刻意測試舊資料／TTL；
  請自行確認來源時間格式可被 forwarder 解析。
- 來源在啟動時一次載入記憶體，啟動後修改來源不會套用。保留順序、重複內容與空行。
- 輸出只追加，不自動清空，也不替換 inode。拒絕來源與輸出是同一檔案（含硬連結）。
  來源檔請勿放在被整個掛載到 `/logs` 的目錄內，避免 emitter 額外讀取來源。
  上述範例適用於只 bind mount `app.log` 的設定。

每秒向 stderr 輸出 `replay_stats`，結束輸出 `replay_summary`，記錄實際寫入量、
執行時間和實際速率；它們代表寫入檔案成功，不代表 Receiver 完成。
計時採單調時鐘，遇到慢寫入或排程延誤不會一次補送落後的配額。
實際速率可能低於目標；`tail -f` 的輪詢也可能使 stdout 呈現批次輸入。
這是可控速率的檔案重播，不保證精準的逐筆抵達間隔。

A／D 使用同一份來源、rate、duration 與 timestamp 模式，分開保存輸入統計。
停止輸入不會自動停止 container 或 receiver；各組應使用相同排空等待時間。
此工具不增加唯一 log ID，也不直接計算端到端 latency。
