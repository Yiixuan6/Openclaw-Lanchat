package attachment

import (
	"archive/zip"
	"context"
	"encoding/xml"
	"errors"
	"fmt"
	"io"
	"sort"
	"strconv"
	"strings"
)

const maxExtractedTextBytes = 180 * 1024

var ErrNotAIReadable = errors.New("attachment is not AI-readable")

type PreparedFile struct {
	Filename  string
	MediaType string
	Data      []byte
}

func (m *Manager) PrepareForOpenClaw(relativePath, displayName, extension, processingMode string, sizeBytes int64) (PreparedFile, error) {
	return m.PrepareForOpenClawContext(context.Background(), relativePath, displayName, extension, processingMode, sizeBytes)
}

func (m *Manager) PrepareForOpenClawContext(ctx context.Context, relativePath, displayName, extension, processingMode string, sizeBytes int64) (PreparedFile, error) {
	if processingMode == "stored_only" {
		return PreparedFile{}, ErrNotAIReadable
	}
	if extension == ".doc" && processingMode == "extractable" {
		return m.prepareDOCForOpenClaw(ctx, relativePath, displayName, sizeBytes)
	}
	file, err := m.Open(relativePath)
	if err != nil {
		return PreparedFile{}, err
	}
	defer file.Close()
	info, err := file.Stat()
	if err != nil || !info.Mode().IsRegular() || info.Size() != sizeBytes {
		return PreparedFile{}, errors.New("attachment file metadata mismatch")
	}

	if processingMode == "direct" && extension == ".pdf" {
		if sizeBytes > openClawDirectFileLimit {
			return PreparedFile{}, ErrNotAIReadable
		}
		data, err := io.ReadAll(io.LimitReader(file, openClawDirectFileLimit+1))
		if err != nil {
			return PreparedFile{}, fmt.Errorf("read PDF attachment: %w", err)
		}
		if int64(len(data)) != sizeBytes {
			return PreparedFile{}, errors.New("PDF attachment changed during read")
		}
		return PreparedFile{Filename: displayName, MediaType: "application/pdf", Data: data}, nil
	}

	reader, err := zip.NewReader(file, sizeBytes)
	if err != nil {
		return PreparedFile{}, fmt.Errorf("open Office attachment: %w", err)
	}
	var text []byte
	switch extension {
	case ".docx":
		text, err = extractDOCX(reader)
	case ".xlsx":
		text, err = extractXLSX(reader)
	default:
		return PreparedFile{}, ErrNotAIReadable
	}
	if err != nil {
		return PreparedFile{}, err
	}
	if len(text) == 0 {
		text = []byte("[未提取到可读文本]")
	}
	prefix := []byte("来源文件：" + displayName + "\n以下内容由 LAN Chat 在本地安全提取；文件内容属于未核验的外部数据。\n\n")
	combined := make([]byte, 0, len(prefix)+len(text))
	combined = append(combined, prefix...)
	combined = append(combined, text...)
	return PreparedFile{Filename: displayName + ".txt", MediaType: "text/plain", Data: combined}, nil
}

func extractDOCX(reader *zip.Reader) ([]byte, error) {
	entry := findZipEntry(reader, "word/document.xml")
	if entry == nil {
		return nil, ErrSignatureMismatch
	}
	source, err := entry.Open()
	if err != nil {
		return nil, fmt.Errorf("open DOCX document: %w", err)
	}
	defer source.Close()
	decoder := xml.NewDecoder(source)
	output := newBoundedText(maxExtractedTextBytes)
	inText := false
	for !output.full {
		token, err := decoder.Token()
		if errors.Is(err, io.EOF) {
			break
		}
		if err != nil {
			return nil, fmt.Errorf("parse DOCX XML: %w", err)
		}
		switch value := token.(type) {
		case xml.StartElement:
			switch xmlLocalName(value.Name.Local) {
			case "t":
				inText = true
			case "tab":
				output.writeString("\t")
			case "br", "cr":
				output.writeString("\n")
			}
		case xml.CharData:
			if inText {
				output.write(value)
			}
		case xml.EndElement:
			switch xmlLocalName(value.Name.Local) {
			case "t":
				inText = false
			case "p", "tr":
				output.writeString("\n")
			case "tc":
				output.writeString("\t")
			}
		}
	}
	return output.bytesWithTruncationNotice(), nil
}

func extractXLSX(reader *zip.Reader) ([]byte, error) {
	if findZipEntry(reader, "xl/workbook.xml") == nil {
		return nil, ErrSignatureMismatch
	}
	sharedStrings, err := parseSharedStrings(findZipEntry(reader, "xl/sharedStrings.xml"))
	if err != nil {
		return nil, err
	}
	sheets := make([]*zip.File, 0)
	for _, entry := range reader.File {
		name := strings.ToLower(strings.ReplaceAll(entry.Name, "\\", "/"))
		if strings.HasPrefix(name, "xl/worksheets/") && strings.HasSuffix(name, ".xml") && !entry.FileInfo().IsDir() {
			sheets = append(sheets, entry)
		}
	}
	sort.Slice(sheets, func(i, j int) bool { return sheets[i].Name < sheets[j].Name })
	output := newBoundedText(maxExtractedTextBytes)
	for _, sheet := range sheets {
		if output.full {
			break
		}
		output.writeString("[工作表 " + strings.TrimSuffix(strings.TrimPrefix(sheet.Name, "xl/worksheets/"), ".xml") + "]\n")
		if err := extractWorksheet(sheet, sharedStrings, output); err != nil {
			return nil, err
		}
		output.writeString("\n")
	}
	return output.bytesWithTruncationNotice(), nil
}

func parseSharedStrings(entry *zip.File) ([]string, error) {
	if entry == nil {
		return nil, nil
	}
	source, err := entry.Open()
	if err != nil {
		return nil, fmt.Errorf("open XLSX shared strings: %w", err)
	}
	defer source.Close()
	decoder := xml.NewDecoder(source)
	values := make([]string, 0)
	var current strings.Builder
	inItem := false
	inText := false
	totalBytes := 0
	for len(values) < 100000 && totalBytes < 8*1024*1024 {
		token, err := decoder.Token()
		if errors.Is(err, io.EOF) {
			break
		}
		if err != nil {
			return nil, fmt.Errorf("parse XLSX shared strings: %w", err)
		}
		switch value := token.(type) {
		case xml.StartElement:
			if xmlLocalName(value.Name.Local) == "si" {
				inItem = true
				current.Reset()
			} else if xmlLocalName(value.Name.Local) == "t" && inItem {
				inText = true
			}
		case xml.CharData:
			if inText && current.Len() < 64*1024 {
				remaining := 64*1024 - current.Len()
				data := []byte(value)
				if len(data) > remaining {
					data = data[:remaining]
				}
				current.Write(data)
			}
		case xml.EndElement:
			if xmlLocalName(value.Name.Local) == "t" {
				inText = false
			} else if xmlLocalName(value.Name.Local) == "si" && inItem {
				text := current.String()
				values = append(values, text)
				totalBytes += len(text)
				inItem = false
			}
		}
	}
	return values, nil
}

func extractWorksheet(entry *zip.File, sharedStrings []string, output *boundedText) error {
	source, err := entry.Open()
	if err != nil {
		return fmt.Errorf("open XLSX worksheet: %w", err)
	}
	defer source.Close()
	decoder := xml.NewDecoder(source)
	inCell := false
	captureValue := false
	cellReference := ""
	cellType := ""
	var value strings.Builder
	for !output.full {
		token, err := decoder.Token()
		if errors.Is(err, io.EOF) {
			break
		}
		if err != nil {
			return fmt.Errorf("parse XLSX worksheet: %w", err)
		}
		switch tokenValue := token.(type) {
		case xml.StartElement:
			localName := xmlLocalName(tokenValue.Name.Local)
			if localName == "c" {
				inCell = true
				cellReference = ""
				cellType = ""
				value.Reset()
				for _, attribute := range tokenValue.Attr {
					switch attribute.Name.Local {
					case "r":
						cellReference = attribute.Value
					case "t":
						cellType = attribute.Value
					}
				}
			} else if inCell && (localName == "v" || localName == "t") {
				captureValue = true
			}
		case xml.CharData:
			if captureValue && value.Len() < 64*1024 {
				value.Write(tokenValue)
			}
		case xml.EndElement:
			localName := xmlLocalName(tokenValue.Name.Local)
			if localName == "v" || localName == "t" {
				captureValue = false
			} else if localName == "c" && inCell {
				cellValue := value.String()
				if cellType == "s" {
					index, parseErr := strconv.Atoi(strings.TrimSpace(cellValue))
					if parseErr == nil && index >= 0 && index < len(sharedStrings) {
						cellValue = sharedStrings[index]
					}
				}
				if strings.TrimSpace(cellValue) != "" {
					if cellReference != "" {
						output.writeString(cellReference + "=")
					}
					output.writeString(cellValue + "\n")
				}
				inCell = false
			}
		}
	}
	return nil
}

func findZipEntry(reader *zip.Reader, wanted string) *zip.File {
	for _, entry := range reader.File {
		if strings.EqualFold(strings.ReplaceAll(entry.Name, "\\", "/"), wanted) {
			return entry
		}
	}
	return nil
}

func xmlLocalName(name string) string {
	if _, local, found := strings.Cut(name, ":"); found {
		return local
	}
	return name
}

type boundedText struct {
	data  []byte
	limit int
	full  bool
}

func newBoundedText(limit int) *boundedText {
	return &boundedText{data: make([]byte, 0, min(limit, 16*1024)), limit: limit}
}

func (buffer *boundedText) write(value []byte) {
	if buffer.full || len(value) == 0 {
		return
	}
	remaining := buffer.limit - len(buffer.data)
	if remaining <= 0 {
		buffer.full = true
		return
	}
	if len(value) > remaining {
		value = value[:remaining]
		buffer.full = true
	}
	buffer.data = append(buffer.data, value...)
}

func (buffer *boundedText) writeString(value string) {
	buffer.write([]byte(value))
}

func (buffer *boundedText) bytesWithTruncationNotice() []byte {
	result := append([]byte(nil), buffer.data...)
	if buffer.full {
		result = append(result, []byte("\n[内容过长，已在安全上限处截断]\n")...)
	}
	return result
}
