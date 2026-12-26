import json
import sys

short = "短文の表示を確認します。"
section = "## 見出し\n\n- 一つ目\n- 二つ目\n\n```sh\ngo test ./...\n```\n"
print(json.dumps({"systemMessage": short if "short" in sys.argv else
                  section * (250 if "overflow" in sys.argv else 10) + "末尾の確認です。"}, ensure_ascii=False))
