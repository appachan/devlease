// Package docs は、devlease docs コマンドで出す文書をバイナリに埋め込む。
// 埋め込むので、動いている版の文書が読める。
package docs

import "embed"

//go:embed *.md
var FS embed.FS
