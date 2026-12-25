#!/usr/bin/env python3
"""Writes the blank files behind the Files page's New button, with Arial as
the font (it displays Persian correctly in the editor; Calibri does not).

    pip install python-docx openpyxl python-pptx
    python3 scripts/make-blank-documents.py
"""
import io
import pathlib
import re
import zipfile

import docx
import openpyxl
import pptx

OUT = pathlib.Path(__file__).resolve().parent.parent / "backend/internal/filebrowser/blank"


def arial(data: bytes) -> bytes:
    """Every font named in the styles and themes becomes Arial."""
    src = zipfile.ZipFile(io.BytesIO(data))
    out = io.BytesIO()
    with zipfile.ZipFile(out, "w", zipfile.ZIP_DEFLATED) as z:
        for item in src.infolist():
            part = src.read(item)
            if item.filename.endswith(".xml") and re.search(r"(styles|theme\d*|fontTable)\.xml$", item.filename):
                xml = part.decode()
                # Word styles that follow the theme: name the font directly.
                xml = re.sub(r"<w:rFonts [^>]*Theme=[^>]*/>",
                             '<w:rFonts w:ascii="Arial" w:hAnsi="Arial" w:cs="Arial" w:eastAsia="Arial"/>', xml)
                xml = re.sub(r'(<a:(?:latin|cs) typeface=")[^"]*(")', r"\1Arial\2", xml)
                xml = re.sub(r'(<a:font script="Arab" typeface=")[^"]*(")', r"\1Arial\2", xml)
                xml = re.sub(r"\b(Calibri Light|Calibri|Cambria)\b", "Arial", xml)
                part = xml.encode()
            z.writestr(item, part)
    return out.getvalue()


def saved(document) -> bytes:
    b = io.BytesIO()
    document.save(b)
    return b.getvalue()


OUT.mkdir(parents=True, exist_ok=True)
slides = pptx.Presentation()
slides.slides.add_slide(slides.slide_layouts[0])
for name, document in (("blank.docx", docx.Document()), ("blank.xlsx", openpyxl.Workbook()), ("blank.pptx", slides)):
    (OUT / name).write_bytes(arial(saved(document)))
    print("wrote", OUT / name)
