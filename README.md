# logfowarder

## 用 containerd 驗證 logreader

這個專案的 `logreader.go` 是 containerd runtime v2 binary logger。你可以用
`test-log-emitter` 這個測試 image，把 host 上的 log 檔 mount 進 container，
再讓 container 把 log 內容寫到 stdout，驗證 `logreader` 是否真的讀得到。

重點流程：

1. build `logreader`
2. build 測試用 `log-emitter` image
3. 用 `ctr run --log-uri binary-v2://...` 啟動 container
4. 從 host append log，觀察 `logreader` 輸出

### Build logreader

```bash
cd logfowarder
go build -o ../bin/logreader .
cd ..
```

注意：`--log-uri` 指到的 binary 是由 containerd daemon 啟動，所以路徑必須是
containerd 所在環境看得到的絕對路徑。如果你的 containerd 跑在 Linux VM 裡，
`bin/logreader` 也要放到那台 VM 裡，而且要 build 成 Linux binary。

### Build 測試 image

如果你有 nerdctl：

```bash
nerdctl build -t log-emitter:local ./test-log-emitter
```

如果是先用 Docker build，再匯入 containerd：

```bash
docker build -t log-emitter:local ./test-log-emitter
docker save log-emitter:local | ctr images import -
```

### 用 containerd 跑測試 container

先準備一個 host log 檔：

```bash
mkdir -p /tmp/logreader-test
printf '[Sun Jul 19 12:00:00 2026] [info] first line\n' > /tmp/logreader-test/app.log
```

用 containerd 啟動 container，並把 stdout/stderr 交給 `logreader`：

```bash
ctr run --rm \
  --log-uri binary-v2:///absolute/path/to/container_logfowarder/bin/logreader \
  --mount type=bind,src=/tmp/logreader-test/app.log,dst=/logs/app.log,options=rbind:ro \
  log-emitter:local \
  log-emitter-test
```

開另一個 terminal，在 host 追加 log：

```bash
printf '[Sun Jul 19 12:00:01 2026] [error] hello from host log\n' >> /tmp/logreader-test/app.log
```

如果有接成功，`logreader` 會印出類似：

```text
time=2026-07-19T12:00:01Z level=error message=hello from host log raw="[Sun Jul 19 12:00:01 2026] [error] hello from host log"
```

也可以 mount 整個 log 目錄：

```bash
ctr run --rm \
  --log-uri binary-v2:///absolute/path/to/container_logfowarder/bin/logreader \
  --mount type=bind,src=/tmp/logreader-test,dst=/logs,options=rbind:ro \
  log-emitter:local \
  log-emitter-test
```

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

至少要把 `sender.address` 改成實際 receiver 的 `host:port`。如果不需要動態
rate API，可以把 `rate_api.url` 留空：

```json
"rate_api": {
  "url": "",
  "poll_interval": "5s"
}
```

如果是用 container 執行，建議把主機上的設定檔掛進固定路徑：

```bash
docker run \
  -v /path/to/config.json:/etc/logreader/config.json \
  your-logreader-image
```

範例可以看 [config.example.json](logfowarder/config.example.json)：

```json
{
  "sender": {
    "address": "receiver.example.com:9000",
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
    "url": "http://client.example.com:8080/log-rate",
    "poll_interval": "5s"
  }
}
```

`rate_api` 是可選的；沒有設定 `url` 時，sender 只使用 config 裡的初始
`sender.rate_per_second`。

## Strategy policy

`strategy.go` 支援五種策略：

- `accept_all`：全部接收。
- `deduplicate`：完全相同的 raw log 不進 queue。
- `drop_by_level`：依照 log level 丟棄，預設丟 `debug` 和 `info`。
- `semantic_duplicate`：用 cosine similarity 判斷語意相似後丟棄。現在先用 token vector，之後可以替換成 sentence embedding。
- `ttl`：判斷 log timestamp 是否超過 TTL，太舊就不進 queue。

沒有設定 policy 欄位時，預設策略是：

- queue usage `< 50%`：`accept_all`
- queue usage `50% - 70%`：`deduplicate`
- queue usage `>= 70%`：`drop_by_level`、`ttl`、`semantic_duplicate`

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
  "url": "http://127.0.0.1:8080",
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
