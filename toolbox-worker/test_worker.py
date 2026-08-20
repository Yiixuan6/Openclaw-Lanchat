import json
from pathlib import Path
import tempfile
import unittest
from unittest import mock
import zipfile

import worker


class WorkerTests(unittest.TestCase):
    def test_safe_filename_rejects_traversal_shape(self):
        self.assertEqual(worker.safe_filename("../../secret.txt"), "secret.txt")
        self.assertEqual(worker.safe_filename(r"..\secret.txt"), "secret.txt")
        with self.assertRaises(worker.ConversionError):
            worker.safe_filename("..")

    def test_csv_to_markdown(self):
        result = worker.csv_to_markdown("名称,数量\n设备,2\n")
        self.assertIn("| 名称 | 数量 |", result)
        self.assertIn("| 设备 | 2 |", result)

    def test_html_conversion_does_not_execute_or_fetch(self):
        result = worker.html_to_markdown(
            "<h1>标题</h1><script>bad()</script><p>正文 <b>加粗</b></p>"
        )
        self.assertIn("# 标题", result)
        self.assertIn("正文 **加粗**", result)
        self.assertNotIn("bad", result)

    def test_markdown_json_is_local_and_bounded(self):
        with tempfile.TemporaryDirectory() as temporary:
            work_dir = Path(temporary)
            source = work_dir / "example.json"
            source.write_text('{"项目":"智联"}', encoding="utf-8")
            result = worker.file_to_markdown(source, "example.json", work_dir)
        self.assertTrue(result["success"])
        self.assertIn('"项目": "智联"', result["markdown"])

    def test_operation_validates_extension_before_libreoffice(self):
        with self.assertRaises(worker.ConversionError):
            worker.convert_uploaded_file("doc-to-docx", "bad.txt", b"test")

    def test_pdf_signature_mismatch_is_rejected(self):
        with self.assertRaises(worker.ConversionError):
            worker.convert_uploaded_file(
                "file-to-markdown", "pretend.pdf", b"not a pdf"
            )

    def test_docx_requires_expected_zip_structure(self):
        with tempfile.TemporaryDirectory() as temporary:
            path = Path(temporary) / "bad.docx"
            with zipfile.ZipFile(path, "w") as archive:
                archive.writestr("[Content_Types].xml", "<Types/>")
            with self.assertRaises(worker.ConversionError):
                worker.validate_file_signature(path, ".docx")

    def test_multipart_requires_exactly_one_file(self):
        with self.assertRaises(worker.ConversionError):
            worker.parse_multipart_file(
                "multipart/form-data; boundary=x", b"--x--\r\n"
            )

    def test_markdown_response_contract(self):
        with mock.patch.object(
            worker,
            "file_to_markdown",
            return_value={
                "success": True,
                "markdown": "# 测试",
                "title": "test",
                "source_type": "TXT",
            },
        ):
            data, content_type, output_name = worker.convert_uploaded_file(
                "file-to-markdown", "test.txt", b"content"
            )
        parsed = json.loads(data)
        self.assertEqual(parsed["markdown"], "# 测试")
        self.assertEqual(content_type, "application/json; charset=utf-8")
        self.assertEqual(output_name, "")


if __name__ == "__main__":
    unittest.main()
