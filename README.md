raf: a shelf for papers

- like jabref and zotero, but slim, in the terminal
- browse, search, tag, rate, star, mark read, take notes
- choose WoW tiers (default), stars, or numeric grades with `rating_system = tier|stars|grade`
- titles in WoW tier colors in tier mode; starring, reading and tiering up pop
- flat library: pdf/, raf/ (data), md/ (notes); no database
- opens papers in sioyek or zathura
- imports your Zotero library; Zotero stays as it is
- adds papers from your downloads: the DOI on the pdf fills in the rest
- full text search inside every pdf
- knows where you are in zathura and sioyek; shows your sioyek highlights
- finds the papers scattered over your disk
- shows page 1 on the card in sixel terminals (foot)
- human designed, AI written
- GPL, linux only, two go modules

```
make
sudo make install
```
