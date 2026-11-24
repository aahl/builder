// Modified or added for XiaoSeek LX04, 2026-10-24. See NOTICE.
// SPDX-License-Identifier: Apache-2.0
package xiaobot

import "testing"

const stoppedSessionDump = `MEDIA SESSION SERVICE (dumpsys media_session)

2 sessions listeners.
User Records:
Record for full_user=0
  Media button session is com.xiaomi.micolauncher/MICO.player.video (userId=0)
  Sessions Stack - have 2 sessions:
    A2dpMediaBrowserService com.android.bluetooth/A2dpMediaBrowserService (userId=0)
      active=true
      state=null

    MICO.player.video com.xiaomi.micolauncher/MICO.player.video (userId=0)
      active=false
      state=PlaybackState {state=1, position=0, buffered position=0, speed=0.0, updated=73008368, actions=516, custom actions=[], active item id=-1, error=null}
      audioAttrs=AudioAttributes: usage=USAGE_MEDIA content=CONTENT_TYPE_UNKNOWN flags=0x0 tags= bundle=null
`

func TestMediaSessionPlaying(t *testing.T) {
	if mediaSessionPlaying(stoppedSessionDump) {
		t.Fatal("stopped player reported as playing")
	}
	playing := `    MICO.player.video com.xiaomi.micolauncher/MICO.player.video (userId=0)
      active=true
      state=PlaybackState {state=3, position=1200, buffered position=0, speed=1.0, updated=73008368, actions=516, custom actions=[], active item id=-1, error=null}
`
	if !mediaSessionPlaying(playing) {
		t.Fatal("playing player reported as idle")
	}
	// Another app playing must not be treated as the speaker's own player.
	other := `    VideoPlayer com.example.player/VideoPlayer (userId=0)
      state=PlaybackState {state=3, position=0, buffered position=0, speed=1.0, updated=1, actions=516, custom actions=[], active item id=-1, error=null}
`
	if mediaSessionPlaying(other) {
		t.Fatal("unrelated session treated as the speaker player")
	}
	if mediaSessionPlaying("") {
		t.Fatal("empty dump reported as playing")
	}
}
