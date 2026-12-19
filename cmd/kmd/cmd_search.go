package main

import (
	"context"
	"fmt"
	"os"
	"strings"

	"github.com/HFunction2013/KugouMusicDownloader/internal/kugou"
)

func (a *app) cmdSearch(ctx context.Context, args []string) error {
	fs := newFlagSet("search")
	typ := fs.String("type", "song", "search type: song, special, album, author, mv, lyric")
	page := fs.Int("page", 1, "page number")
	pageSize := fs.Int("pagesize", 20, "results per page")
	tag := fs.String("tag", "", "optional search tag")
	jsonOut := fs.Bool("json", false, "output raw JSON")
	pos, err := parseInterspersed(fs, args)
	if err != nil {
		return err
	}
	keywords := strings.TrimSpace(strings.Join(pos, " "))
	if keywords == "" {
		return fmt.Errorf("usage: kmd search [--type song|special|album|author|mv|lyric] <keywords...>")
	}
	c, err := a.getClient()
	if err != nil {
		return err
	}
	maybeAutoClaimVip(ctx, c)
	resp, err := c.Search(ctx, kugou.SearchParams{
		Keywords: keywords,
		Type:     *typ,
		Page:     *page,
		PageSize: *pageSize,
		Tag:      *tag,
	})
	if err != nil {
		printAPIErrorHints(err)
		return fmt.Errorf("search: %w", err)
	}
	if *jsonOut {
		printJSON(os.Stdout, resp.Body)
		return nil
	}
	switch strings.ToLower(*typ) {
	case "special":
		items := kugou.ParsePlaylistSearchItems(resp)
		if len(items) == 0 {
			fmt.Println("No playlists found.")
			return nil
		}
		for i, it := range items {
			fmt.Printf("%d. %s\n", i+1, it.Name)
			fmt.Printf("   global_collection_id: %s | songs: %d | plays: %d | by: %s\n",
				it.GlobalID, it.SongCount, it.PlayCount, it.Creator)
		}
		fmt.Println("\nDownload a playlist with: kmd download-playlist <global_collection_id>")
	case "mv":
		items := kugou.ParseMVSearchItems(resp)
		if len(items) == 0 {
			fmt.Println("No MVs found.")
			return nil
		}
		for i, it := range items {
			fmt.Printf("%d. %s", i+1, it.Name)
			if it.Singer != "" {
				fmt.Printf(" - %s", it.Singer)
			}
			fmt.Printf(" [MV]\n   mv_hash: %s | mv_id: %s | duration: %s\n",
				it.Hash, it.MvID, formatDuration(it.Duration))
		}
		fmt.Println("\nDownload an MV with: kmd download-mv <mv_hash>")
	case "album":
		items := kugou.ParseAlbumSearchItems(resp)
		if len(items) == 0 {
			fmt.Println("No albums found.")
			return nil
		}
		for i, it := range items {
			fmt.Printf("%d. %s - %s\n   album_id: %s | songs: %d | publish: %s\n",
				i+1, it.Singer, it.Name, it.AlbumID, it.SongCount, it.Publish)
		}
	case "author":
		items := kugou.ParseAuthorSearchItems(resp)
		if len(items) == 0 {
			fmt.Println("No artists found.")
			return nil
		}
		for i, it := range items {
			fmt.Printf("%d. %s | author_id: %s | fans: %d | songs: %d | albums: %d\n",
				i+1, it.Name, it.AuthorID, it.FansNum, it.AudioCount, it.AlbumCount)
		}
	case "lyric":
		items := kugou.ParseLyricSearchItems(resp)
		if len(items) == 0 {
			fmt.Println("No results found.")
			return nil
		}
		for i, it := range items {
			fmt.Printf("%d. %s - %s\n   hash: %s | album_id: %s | album_audio_id: %s | %s\n",
				i+1, it.Singer, it.Name, it.Hash, it.AlbumID, it.MixSongID, formatDuration(it.Duration))
		}
	default:
		items := kugou.ParseSongSearchItems(resp)
		if len(items) == 0 {
			fmt.Println("No songs found.")
			return nil
		}
		for i, it := range items {
			fmt.Printf("%d. %s - %s", i+1, it.Singer, it.Name)
			if it.Privilege != 0 {
				fmt.Printf(" [VIP]")
			}
			fmt.Println()
			fmt.Printf("   hash: %s | album_id: %s | album_audio_id: %s | duration: %s",
				it.Hash, it.AlbumID, it.MixSongID, formatDuration(it.Duration))
			if it.Privilege != 0 {
				fmt.Printf(" | privilege: %d", it.Privilege)
			}
			fmt.Println()
		}
		fmt.Println("\nDownload a song with: kmd download <hash> --album-id <album_id> --album-audio-id <album_audio_id> --name \"<singer> - <song>\"")
	}
	return nil
}

func (a *app) cmdHot(ctx context.Context, args []string) error {
	fs := newFlagSet("hot")
	jsonOut := fs.Bool("json", false, "output raw JSON")
	if _, err := parseInterspersed(fs, args); err != nil {
		return err
	}
	c, err := a.getClient()
	if err != nil {
		return err
	}
	maybeAutoClaimVip(ctx, c)
	resp, err := c.SearchHot(ctx)
	if err != nil {
		printAPIErrorHints(err)
		return fmt.Errorf("hot search: %w", err)
	}
	if *jsonOut {
		printJSON(os.Stdout, resp.Body)
		return nil
	}
	data := resp.DataMap()
	boards := kugou.AsSlice(data["list"])
	if len(boards) == 0 {
		printMapLines(os.Stdout, resp.Body, "")
		return nil
	}
	for _, rawBoard := range boards {
		board := kugou.AsMap(rawBoard)
		if board == nil {
			continue
		}
		fmt.Printf("== %s ==\n", kugou.MapString(board, "name"))
		for i, rawKW := range kugou.AsSlice(board["keywords"]) {
			kw := kugou.AsMap(rawKW)
			if kw == nil {
				continue
			}
			fmt.Printf("%2d. %s\n", i+1, kugou.MapString(kw, "keyword"))
		}
		fmt.Println()
	}
	return nil
}
