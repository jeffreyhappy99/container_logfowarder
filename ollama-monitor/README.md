# Ollama semantic monitor

這是獨立的 log 語意近似比對工具，不會修改或依賴原本的 `logfowarder`。

先準備模型並建置：

```bash
ollama pull nomic-embed-text
cd ollama-monitor
go build -o ../bin/ollama-monitor .
cd ..
```

每行輸入一筆 log：

```bash
printf '%s\n' \
  'database connection timeout' \
  'database server connection timed out' \
  'user login succeeded' | \
  ./bin/ollama-monitor -threshold 0.92
```

也可以讀取既有資料：

```bash
./bin/ollama-monitor \
  -model nomic-embed-text \
  -threshold 0.92 \
  -history-size 100 < logs.txt > ollama-result.jsonl
```

輸出為 JSON Lines，包含原始訊息、最高相似度、最接近的歷史訊息，以及 `semantic_duplicate` 判斷。Ollama 無法連線時會在該筆結果輸出 `error`，並繼續處理後續資料。

環境變數 `OLLAMA_HOST` 與 `OLLAMA_EMBED_MODEL` 可取代預設的 `http://127.0.0.1:11434` 和 `nomic-embed-text`。

## 和原本 strategy 比較

準備 JSON Lines 測試集，每一行放兩段 log 與人工判定的正確答案：

```json
{"text_a":"database connection timeout","text_b":"database server connection timed out","similar":true}
{"text_a":"user login succeeded","text_b":"database connection timeout","similar":false}
```

執行 A/B 測試：

```bash
./bin/ollama-monitor \
  -mode compare \
  -token-threshold 0.92 \
  -threshold 0.92 \
  < ollama-monitor/pairs.example.jsonl \
  > comparison-result.jsonl
```

工具會用與原本 `strategy.go` 相同的 tokenization 與 cosine 算法計算 token 分數，再用同一組 pair 計算 Ollama 分數。最後一行的 `summary` 會列出兩者的 accuracy、precision、recall、F1，以及 `winner_by_f1`。

評估時以「不相似」為正類，混淆矩陣定義如下：

- TP：實際不相似，且正確判斷為不相似。
- TN：實際相似，且正確判斷為相似。
- FP：實際相似，但錯誤判斷為不相似。
- FN：實際不相似，但錯誤判斷為相似。

速度統計包含 `total_ms`、`average_ms`、P50、P95、P99 和 `pairs_per_second`。每個 pair 也包含 `token_elapsed_us` 與 `ollama_elapsed_ms`。Ollama 第一筆通常包含模型載入成本，因此獨立列為 `cold_start_ms`，其他欄位使用排除第一筆後的穩態資料。Ollama 時間包含兩段文字的 embedding HTTP 呼叫及 cosine 計算；token 時間包含切字、建立向量及 cosine 計算。

門檻會明顯影響結果。公平的作法是先用一組 validation data 分別尋找兩種方法適合的門檻，再用另一組 test data 比較，不能只用幾個範例或強迫兩者使用相同門檻。
