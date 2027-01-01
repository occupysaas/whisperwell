package slackexport

import (
	"strings"

	"github.com/occupysaas/whisperwell/internal/markup"
)

// codes are those that have no name in common.
var codes = map[string]string{
	"thumbsup": "1f44d", "thumbsdown": "1f44e", "white_check_mark": "2705", "heavy_check_mark": "2714", "ballot_box_with_check": "2611",
	"heavy_multiplication_x": "2716", "grin": "1f601", "satisfied": "1f606", "slightly_smiling_face": "1f642", "simple_smile": "1f642",
	"slightly_frowning_face": "1f641", "thinking_face": "1f914", "face_with_rolling_eyes": "1f644", "ok_hand": "1f44c", "star2": "1f31f",
	"hourglass_flowing_sand": "23f3", "lock": "1f512", "unlock": "1f513", "v": "270c", "crossed_fingers": "1f91e", "the_horns": "1f918",
	"facepalm": "1f926", "no_entry_sign": "1f6ab", "arrow_up": "2b06", "arrow_down": "2b07", "arrow_left": "2b05", "arrow_right": "27a1",
	"arrows_counterclockwise": "1f504", "large_blue_circle": "1f535", "large_green_circle": "1f7e2", "nerd_face": "1f913", "hugging_face": "1f917",
	"upside_down_face": "1f643", "neutral_face": "1f610", "robot_face": "1f916", "hankey": "1f4a9", "unicorn_face": "1f984", "christmas_tree": "1f384",
	"first_place_medal": "1f947", "dart": "1f3af", "telephone_receiver": "1f4de", "pushpin": "1f4cc", "round_pushpin": "1f4cd", "mag": "1f50d",
	"chart_with_upwards_trend": "1f4c8", "chart_with_downwards_trend": "1f4c9", "moneybag": "1f4b0", "pencil2": "270f", "mega": "1f4e3",
	"thought_balloon": "1f4ad", "heavy_plus_sign": "2795", "heavy_minus_sign": "2796", "information_source": "2139", "facepunch": "1f44a",
	"spock-hand": "1f596", "call_me_hand": "1f919", "writing_hand": "270d", "point_up_2": "1f446", "stuck_out_tongue_winking_eye": "1f61c",
	"kissing_heart": "1f618", "money_mouth_face": "1f911", "zipper_mouth_face": "1f910", "drooling_face": "1f924", "star-struck": "1f929",
	"shrug": "1f937", "man-shrugging": "1f937", "woman-shrugging": "1f937", "man-facepalming": "1f926", "woman-facepalming": "1f926",
}

// names are those of this server, by code.
var names = func() map[string]string {
	all := map[string]string{}
	for code, list := range markup.EmojiNames() {
		if len(list) > 0 {
			all[code] = list[0]
		}
	}
	return all
}()

// emoji finds the one that Slack calls name. A skin tone is left out.
func emoji(name string) (ours, code string, ok bool) {
	name, _, _ = strings.Cut(name, "::")
	code = codes[name]
	if code == "" {
		code = markup.EmojiCode(name)
	}
	ours = names[code]
	return ours, code, ours != ""
}
