# Changelog

## [1.2.1](https://github.com/konono/sokki/compare/v1.2.0...v1.2.1) (2026-12-31)


### Performance Improvements

* drop the padding mask for single-chunk audio in the Cohere worker ([#48](https://github.com/konono/sokki/issues/48)) ([a2b89d4](https://github.com/konono/sokki/commit/a2b89d4a2484dc1afb9adc6b84a127b1d68ad430))

## [1.2.0](https://github.com/konono/sokki/compare/v1.1.0...v1.2.0) (2026-12-24)


### Features

* finish the meeting board with a separate model (summary.final) ([#39](https://github.com/konono/sokki/issues/39)) ([991899e](https://github.com/konono/sokki/commit/991899e1802b23b5f1d9d5c427586277e135661e))
* rewrite the meeting-board prompt from the incremental comparison (v10) ([#42](https://github.com/konono/sokki/issues/42)) ([2dbec2c](https://github.com/konono/sokki/commit/2dbec2ca4d8ed6fc604f06245114527957258a70))
* update only the current topics during the meeting (summary.update: topic) ([#43](https://github.com/konono/sokki/issues/43)) ([0bf44dd](https://github.com/konono/sokki/commit/0bf44dde024afbef65cdfc192154576482cbd1d9))

## [1.1.0](https://github.com/konono/sokki/compare/v1.0.1...v1.1.0) (2026-12-21)


### Features

* add sokki-replay to inventory saved meetings and replay translation ([#32](https://github.com/konono/sokki/issues/32)) ([85808d6](https://github.com/konono/sokki/commit/85808d62502c0823ae828a5ed003588ffd673f52))
* bound and clean the managed oMLX prefix cache ([#38](https://github.com/konono/sokki/issues/38)) ([8ebc15e](https://github.com/konono/sokki/commit/8ebc15ee5adc074ef4501174c554fb6c114809f1))
* land [#35](https://github.com/konono/sokki/issues/35) and [#36](https://github.com/konono/sokki/issues/36) on main (blind translation pairs, PLaMo prompt format) ([#37](https://github.com/konono/sokki/issues/37)) ([efbec2d](https://github.com/konono/sokki/commit/efbec2d1b13b8b83c9a2a6bec227e63559937159))
* replay the meeting board with a local model (sokki-replay board) ([#34](https://github.com/konono/sokki/issues/34)) ([cf5628f](https://github.com/konono/sokki/commit/cf5628faaee7f4638a59d0f36916354dd3ebfb4d))
* show provisional translations of interim lines (translation.interim, experimental) ([#33](https://github.com/konono/sokki/issues/33)) ([ee494f7](https://github.com/konono/sokki/commit/ee494f72ca89c5e9c39bab90ec3f87b1f8c202eb))
* summarize with a local oMLX server (llm.base_url) ([#31](https://github.com/konono/sokki/issues/31)) ([cb33867](https://github.com/konono/sokki/commit/cb33867b001ddd7bc2ae108f96b99df9efde2b28))
* translate English to Japanese with a local LLM (oMLX), line by line ([#29](https://github.com/konono/sokki/issues/29)) ([649238f](https://github.com/konono/sokki/commit/649238f69c0eac4d8f25a30022a9cee3409ad604))

## [1.0.1](https://github.com/konono/sokki/compare/v1.0.0...v1.0.1) (2026-12-18)


### Bug Fixes

* stop ASR repetition loops from flooding the transcript ([#27](https://github.com/konono/sokki/issues/27)) ([ff715e5](https://github.com/konono/sokki/commit/ff715e51b8c67013cb7de5b77aef8bc298662600))

## [1.0.0](https://github.com/konono/sokki/compare/v0.3.0...v1.0.0) (2026-12-10)


### ⚠ BREAKING CHANGES

* auto-summary is off unless enabled with

### Features

* correct terms whose reading is close with a built-in glossary ([#26](https://github.com/konono/sokki/issues/26)) ([21cfed9](https://github.com/konono/sokki/commit/21cfed9d1a1d587d01cd9625a8e110b77c7fb681))
* multiple dictionary files and a built-in tech dictionary ([#25](https://github.com/konono/sokki/issues/25)) ([3a5790d](https://github.com/konono/sokki/commit/3a5790d29b177d7b4c3190992e87c5ca28b41683))
* shorter --help, grouped option list and Japanese flag errors ([#21](https://github.com/konono/sokki/issues/21)) ([0f1ace6](https://github.com/konono/sokki/commit/0f1ace6d7205721c60af93c70dc4ec36e7b5a878))
* turn auto-summary off by default ([#24](https://github.com/konono/sokki/issues/24)) ([3443ca8](https://github.com/konono/sokki/commit/3443ca8d1d33690263faf9b28320f503377ccfa4))


### Bug Fixes

* close open IPC connections so Server.Close does not hang ([#20](https://github.com/konono/sokki/issues/20)) ([3903e12](https://github.com/konono/sokki/commit/3903e12e396ad20e3c454b7ad0b8c2506dfdf371))

## [0.3.0](https://github.com/konono/sokki/compare/v0.2.0...v0.3.0) (2026-12-09)


### Features

* add sokki update to install the latest release ([#19](https://github.com/konono/sokki/issues/19)) ([44effb7](https://github.com/konono/sokki/commit/44effb731c56ecead38d3efc24f3b8dd0a1f3d44))
* make Cohere the default and set it up on first run ([#12](https://github.com/konono/sokki/issues/12)) ([aff0d5b](https://github.com/konono/sokki/commit/aff0d5bb1e6773bc20e5f29dbab1ad2322e0aaf4))
* support Windows ([#14](https://github.com/konono/sokki/issues/14)) ([c95f37a](https://github.com/konono/sokki/commit/c95f37a583fda3f0425b2946c35e13137b5cfac8))
* transcribe video and audio files with sokki transcribe ([#16](https://github.com/konono/sokki/issues/16)) ([0b35066](https://github.com/konono/sokki/commit/0b350667d8b4d785a484715ab6dfa2f0f9521a12))


### Bug Fixes

* keep the profile example on the default Cohere backend ([#18](https://github.com/konono/sokki/issues/18)) ([a2967c8](https://github.com/konono/sokki/commit/a2967c83d816b57e9e4e96fc2242dab71b4688c6))
* say right away that sokki is stopping when Ctrl-C is pressed ([#15](https://github.com/konono/sokki/issues/15)) ([37e0524](https://github.com/konono/sokki/commit/37e0524c4e4ec3bc4753baf3414056789fa0ff07))

## [0.2.0](https://github.com/konono/sokki/compare/v0.1.0...v0.2.0) (2026-12-09)


### Features

* add AI-generated meeting title to saved file names ([#2](https://github.com/konono/sokki/issues/2)) ([669a036](https://github.com/konono/sokki/commit/669a036281c0f6d9cec527c3e511ea4705033636))
* add ASR evaluation command and experimental Cohere Transcribe 2 backend ([#5](https://github.com/konono/sokki/issues/5)) ([a135aeb](https://github.com/konono/sokki/commit/a135aeb1e54c1e9e95fcb0f5640864bb750b48a0))
* add replacement dictionary for recognized text ([#7](https://github.com/konono/sokki/issues/7)) ([586d30a](https://github.com/konono/sokki/commit/586d30a8b39097d250856e6bd57063f8a0349b5a))
* default final strategy to whole for the Cohere backend ([#8](https://github.com/konono/sokki/issues/8)) ([b5f7948](https://github.com/konono/sokki/commit/b5f7948c59fbb69d5493ca2ea7392747307f590f))
* **eval:** score long-form audio through the recording pipeline ([#6](https://github.com/konono/sokki/issues/6)) ([7c26aaa](https://github.com/konono/sokki/commit/7c26aaabd908a17e0a8fce20769555f796cf8b2d))
* **vad:** pick up quiet speakers without breaking on noise ([#9](https://github.com/konono/sokki/issues/9)) ([33276d1](https://github.com/konono/sokki/commit/33276d1dc5fa83130d1b3ad03fbb18a12a06573c))
* **vad:** split long speech at the quietest point instead of mid-word ([#11](https://github.com/konono/sokki/issues/11)) ([356f986](https://github.com/konono/sokki/commit/356f986c9ff5aad3a0b7c2727fc26acd274cc8c3))

## 0.1.0 (2026-10-20)


### Features

* add automated releases and version reporting ([eee48f2](https://github.com/konono/sokki/commit/eee48f2b43dd4c1e38ec563c8fd2050076982355))


### Bug Fixes

* make CLI tests portable and bound summary child shutdown ([732f921](https://github.com/konono/sokki/commit/732f921951689f8e0165f5ee1665db0a1ff385b5))
