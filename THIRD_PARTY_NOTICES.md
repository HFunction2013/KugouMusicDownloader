# Third-Party Notices

## Unlock Music CLI (`unlock-music.dev/cli`)

KGM decryption in `internal/decrypt` uses the `algo/kgm` decoder from
[Unlock Music CLI](https://git.unlock-music.dev/um/cli) (`v0.2.12`).

The source needed for KGM decryption and its shared helpers are bundled under
`third_party/unlock-music-cli/`. It is distributed under the MIT License:

```
MIT License

Copyright (c) 2020-2021 Unlock Music

Permission is hereby granted, free of charge, to any person obtaining a copy
of this software and associated documentation files (the "Software"), to deal
in the Software without restriction, including without limitation the rights
to use, copy, modify, merge, publish, distribute, sublicense, and/or sell
copies of the Software, and to permit persons to whom the Software is
furnished to do so, subject to the following conditions:

The above copyright notice and this permission notice shall be included in all
copies or substantial portions of the Software.

THE SOFTWARE IS PROVIDED "AS IS", WITHOUT WARRANTY OF ANY KIND, EXPRESS OR
IMPLIED, INCLUDING BUT NOT LIMITED TO THE WARRANTIES OF MERCHANTABILITY,
FITNESS FOR A PARTICULAR PURPOSE AND NONINFRINGEMENT. IN NO EVENT SHALL THE
AUTHORS OR COPYRIGHT HOLDERS BE LIABLE FOR ANY CLAIM, DAMAGES OR OTHER
LIABILITY, WHETHER IN AN ACTION OF CONTRACT, TORT OR OTHERWISE, ARISING FROM,
OUT OF OR IN CONNECTION WITH THE SOFTWARE OR THE USE OR OTHER DEALINGS IN THE
SOFTWARE.
```

See `third_party/unlock-music-cli/LICENSE` for the original license file.

## Unlock Music MMKV (`unlock-music.dev/mmkv`)

`unlock-music.dev/mmkv` (`v0.1.0`) is part of the Unlock Music project and is
bundled under `third_party/unlock-music-mmkv/` for reading MMKV key vaults used
by the KGM decoder. It is distributed under the MIT License of the Unlock
Music project.

## KuGouMusicApi

The API protocol, signing, encryption, and KRC decoding algorithm are ported
from [MakcRe/KuGouMusicApi](https://github.com/MakcRe/KuGouMusicApi), which is
distributed under the MIT License (Copyright (c) 2023 MakcRe).

## Other dependencies

Other Go module dependencies are listed in `go.mod` / `go.sum` and retain their
respective licenses. Notable dependencies include `github.com/mdp/qrterminal`,
`go.uber.org/zap`, and the pure-Go SQLite driver used by Unlock Music for KGM
v5 key databases.
