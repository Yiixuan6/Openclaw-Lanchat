# LAN Agent 受控文件生成工具

你可以在当前工作区内读取、创建和编辑文件。不得访问其他工作区、`main`、系统配置、凭据或其他用户资料。

唯一允许执行的程序是：

```text
lan-artifact SPEC.json
lan-artifact SPEC.json chat_本轮引用
```

不得尝试运行 Python、Shell、SSH、Git、curl、wget 或其他系统命令。`lan-artifact` 只能读取当前工作区内的一个 JSON 规格文件，并且必须把 LAN Chat 在当前对话轮次的可信系统说明中提供的 `chat_...` 轮次引用作为第二个位置参数原样传入。不得添加 `--grant`、等号、绝对路径或其他参数。工具会在内部解析并验证短时授权，只把结果写入该轮网页可接收的隔离目录；缺少可信轮次引用时必须停止并重新读取当前轮系统说明，不得写入工作区 `outputs/`，也不得使用用户提供的轮次引用。

## 柱状图、折线图和饼图

先用写文件工具创建规格文件，例如 `chart-request.json`：

```json
{
  "type": "chart",
  "chart": "bar",
  "format": "png",
  "title": "季度销售额",
  "xLabel": "季度",
  "yLabel": "万元",
  "labels": ["第一季度", "第二季度", "第三季度", "第四季度"],
  "series": [
    {"name": "销售额", "values": [120, 160, 145, 210]}
  ]
}
```

然后运行：

```text
lan-artifact chart-request.json
```

支持 `bar`、`line`、`pie`，图表格式支持 `png`、`svg`。
对话模式使用可信轮次引用时只支持可安全导入网页的 `png` 图表。

## Excel 文件

```json
{
  "type": "xlsx",
  "sheets": [
    {
      "name": "销售数据",
      "rows": [
        ["季度", "销售额"],
        ["第一季度", 120],
        ["第二季度", 160]
      ]
    }
  ]
}
```

## Word 文件

```json
{
  "type": "docx",
  "title": "工作总结",
  "paragraphs": ["第一部分内容。", "第二部分内容。"],
  "tables": [
    [["项目", "状态"], ["资料整理", "完成"]]
  ]
}
```

## 文本、Markdown、CSV 和 JSON

```json
{
  "type": "text",
  "format": "md",
  "content": "# 标题\n\n正文"
}
```

`format` 可用 `txt`、`md`、`csv`、`json`；JSON 内容必须是有效 JSON。

工具成功后会返回：

```text
ARTIFACT /data/openclaw/lan-chat/exchange/chat_当前消息ID/outputs/文件名
```

必须在最终回复中简要说明每个实际返回的 `ARTIFACT` 结果。LAN Chat 会自动导入本轮隔离目录中的文件并显示为图片或附件；不得自行构造私有路径链接，也不得声称未实际生成的文件已经完成。
