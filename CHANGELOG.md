# Changelog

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
