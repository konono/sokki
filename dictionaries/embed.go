// Package dictionaries は sokki に内蔵する置換辞書と用語集。
//
// tech-ja.yaml (置換辞書) と terms-ja.yaml (用語集) は設定ファイルに何も書かなくても
// 使われる (transcription.builtin_dictionary で両方とも無効化できる)。辞書を直すときはこれらのファイルを編集してリリースすれば、
// sokki update で実行ファイルと一緒に新しくなる。
package dictionaries

import _ "embed"

// TechJAName は内蔵辞書の名前 (表示用)。
const TechJAName = "tech-ja.yaml"

// TechJA は技術・製品名と、よく誤認識される一般の用語の辞書 (日本語の会議向け)。
//
//go:embed tech-ja.yaml
var TechJA []byte

// TermsJAName は内蔵の用語集の名前 (表示用)。
const TermsJAName = "terms-ja.yaml"

// TermsJA は用語集 (正しい表記と読み)。読みが近い認識結果も直す (internal/glossary)。
//
//go:embed terms-ja.yaml
var TermsJA []byte

// GuardJA は用語集で置き換えない実在の語 (1 行 1 語)。読みが用語に近くても、
// この語そのものが認識された場合は直さない (「テラターム」を Terraform にしない など)。
//
//go:embed guard-ja.txt
var GuardJA []byte
