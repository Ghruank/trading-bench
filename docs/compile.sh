#!/bin/bash
cd docs
pdflatex submission.tex
pdflatex submission.tex  # twice for TOC
echo "Done: docs/submission.pdf"
