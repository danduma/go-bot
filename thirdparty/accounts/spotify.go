package accounts

import (
	"context"
	"encoding/json"
	"strings"
	"time"
)

const spotifyAPI = "https://api.spotify.com/v1"

// Provider contracts checked against the Personal API documentation:
// https://developer.spotify.com/personal/documentation/web-api/reference/get-users-saved-tracks
// https://developer.spotify.com/personal/documentation/web-api/reference/get-users-top-artists-and-tracks
// https://developer.spotify.com/personal/documentation/web-api/reference/create-playlist
// https://developer.spotify.com/personal/documentation/web-api/reference/add-items-to-playlist

type spotifyTrack struct {
	ID, Name string
	Artists  []struct{ Name string }
	Album    struct{ Name string }
	URLs     struct{ Spotify string } `json:"external_urls"`
}

func (track spotifyTrack) item(added string) Item {
	artists := make([]string, 0, len(track.Artists))
	for _, artist := range track.Artists {
		artists = append(artists, artist.Name)
	}
	author := strings.Join(artists, ", ")
	at, _ := time.Parse(time.RFC3339, added)
	// Include the readable metadata in the version so a renamed track is indexed
	// again even though Spotify has no modification timestamp for tracks.
	version, _ := json.Marshal(track)
	return Item{ID: track.ID, Version: added + string(version), Title: track.Name,
		URL: track.URLs.Spotify, Author: author, At: at,
		Text: tidy(track.Name + "\n" + author + "\n" + track.Album.Name)}
}

func listSpotifyLibrary(ctx context.Context, c *Client, emit func(Item) error) error {
	address := spotifyAPI + "/me/tracks?limit=50"
	for address != "" {
		var page struct {
			Items []struct {
				Added string        `json:"added_at"`
				Track *spotifyTrack `json:"track"`
			}
			Next string
		}
		if err := c.get(ctx, address, nil, &page); err != nil {
			return err
		}
		for _, saved := range page.Items {
			// Spotify can return null for an unavailable track.
			if saved.Track == nil || saved.Track.ID == "" {
				continue
			}
			if err := emit(saved.Track.item(saved.Added)); err != nil {
				return err
			}
		}
		address = page.Next
	}
	return nil
}

func listSpotifyTop(ctx context.Context, c *Client, emit func(Item) error) error {
	address := spotifyAPI + "/me/top/tracks?limit=50&time_range=medium_term"
	for address != "" {
		var page struct {
			Items []spotifyTrack
			Next  string
		}
		if err := c.get(ctx, address, nil, &page); err != nil {
			return err
		}
		for _, track := range page.Items {
			if track.ID == "" {
				continue
			}
			if err := emit(track.item("")); err != nil {
				return err
			}
		}
		address = page.Next
	}
	return nil
}

// Spotify defaults new playlists to public. Require an explicit private value
// before treating creation as reversible; sharing remains an approval action.
func spotifyPrivatePlaylist(e edit) bool {
	if !only("name", "description", "public", "collaborative")(e) {
		return false
	}
	fields, ok := e.fields()
	public, present := fields["public"].(bool)
	collaborative, exists := fields["collaborative"]
	return ok && present && !public && (!exists || collaborative == false)
}

var spotifyChanges = []Change{
	{Method: "POST", Path: "/v1/me/playlists", If: spotifyPrivatePlaylist},
	// The grant has playlist-modify-private only, so this cannot publish to a
	// public playlist. Removing items and replacing a playlist still ask.
	{Method: "POST", Path: "/v1/playlists/*/items", If: only("uris", "position")},
}
