// Package dictionaries は sokki に内蔵する置換辞書。
//
// tech-ja.yaml は設定ファイルに何も書かなくても使われる (transcription.builtin_dictionary
// で無効化できる)。辞書を直すときは tech-ja.yaml を編集してリリースすれば、
// sokki update で実行ファイルと一緒に新しくなる。
package dictionaries

import _ "embed"

// TechJAName は内蔵辞書の名前 (表示用)。
const TechJAName = "tech-ja.yaml"

// TechJA は技術・製品名と、よく誤認識される一般の用語の辞書 (日本語の会議向け)。
//
//go:embed tech-ja.yaml
var TechJA []byte
