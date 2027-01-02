package mrkdwn

import (
	_ "embed"
	"maps"
	"slices"
	"strconv"
	"strings"

	"github.com/occupysaas/whisperwell/internal/markup"
)

// codes are what Slack calls otherwise than Zulip, or uses for another emoji.
var codes = map[string]string{
	"+1": "1f44d", "-1": "1f44e",
	"8ball": "1f3b1", "adult": "1f9d1", "arrow_backward": "25c0", "arrow_double_down": "23ec", "arrow_double_up": "23eb", "arrow_down": "2b07",
	"arrow_down_small": "1f53d", "arrow_forward": "25b6", "arrow_heading_down": "2935", "arrow_heading_up": "2934", "arrow_left": "2b05",
	"arrow_lower_left": "2199", "arrow_lower_right": "2198", "arrow_right": "27a1", "arrow_right_hook": "21aa", "arrow_up": "2b06",
	"arrow_up_down": "2195", "arrow_up_small": "1f53c", "arrow_upper_left": "2196", "arrow_upper_right": "2197", "arrows_clockwise": "1f503",
	"arrows_counterclockwise": "1f504", "ballot_box_with_ballot": "1f5f3", "ballot_box_with_check": "2611", "biohazard_sign": "2623",
	"black_square_for_stop": "23f9", "bookmark_tabs": "1f4d1", "bridge_at_night": "1f309", "busstop": "1f68f", "bust_in_silhouette": "1f464",
	"busts_in_silhouette": "1f465", "calendar": "1f4c6", "call_me_hand": "1f919", "camera_with_flash": "1f4f8", "cat": "1f431", "cat2": "1f408",
	"chart": "1f4b9", "chart_with_downwards_trend": "1f4c9", "chart_with_upwards_trend": "1f4c8", "cheese_wedge": "1f9c0", "chocolate_bar": "1f36b",
	"christmas_tree": "1f384", "clapper": "1f3ac", "clinking_glasses": "1f942", "closed_lock_with_key": "1f510", "clown_face": "1f921",
	"confetti_ball": "1f38a", "construction": "1f6a7", "cow": "1f42e", "cow2": "1f404", "crescent_moon": "1f319", "crossed_fingers": "1f91e",
	"crossed_swords": "2694", "crying_cat_face": "1f63f", "curly_loop": "27b0", "currency_exchange": "1f4b1", "dart": "1f3af", "date": "1f4c5",
	"dizzy": "1f4ab", "dizzy_face": "1f635", "dog": "1f436", "dog2": "1f415", "dollar": "1f4b5", "double_vertical_bar": "23f8",
	"dromedary_camel": "1f42a", "drooling_face": "1f924", "droplet": "1f4a7", "drum_with_drumsticks": "1f941", "envelope_with_arrow": "1f4e9",
	"euro": "1f4b6", "eyeglasses": "1f453", "face_with_cowboy_hat": "1f920", "face_with_head_bandage": "1f915", "face_with_rolling_eyes": "1f644",
	"facepalm": "1f926", "facepunch": "1f44a", "fearful": "1f628", "feet": "1f43e", "film_projector": "1f4fd", "first_place_medal": "1f947",
	"football": "1f3c8", "fox_face": "1f98a", "fried_egg": "1f373", "fuelpump": "26fd", "full_moon_with_face": "1f31d", "game_die": "1f3b2",
	"globe_with_meridians": "1f310", "golf": "26f3", "grin": "1f601", "guardsman": "1f482", "hankey": "1f4a9", "hatched_chick": "1f425",
	"heart_decoration": "1f49f", "heartpulse": "1f497", "heavy_check_mark": "2714", "heavy_division_sign": "2797", "heavy_dollar_sign": "1f4b2",
	"heavy_exclamation_mark": "2757", "heavy_minus_sign": "2796", "heavy_multiplication_x": "2716", "heavy_plus_sign": "2795", "high_heel": "1f460",
	"honey_pot": "1f36f", "horse": "1f434", "hourglass": "231b", "hourglass_flowing_sand": "23f3", "hugging_face": "1f917",
	"i_love_you_hand_sign": "1f91f", "ice_cube": "1f9ca", "icecream": "1f366", "inbox_tray": "1f4e5", "incoming_envelope": "1f4e8",
	"information_source": "2139", "jack_o_lantern": "1f383", "japanese_goblin": "1f47a", "japanese_ogre": "1f479", "kissing": "1f617",
	"kissing_closed_eyes": "1f61a", "kissing_heart": "1f618", "kissing_smiling_eyes": "1f619", "large_blue_circle": "1f535",
	"large_green_circle": "1f7e2", "large_green_square": "1f7e9", "large_orange_circle": "1f7e0", "large_purple_circle": "1f7e3",
	"large_red_square": "1f7e5", "large_yellow_circle": "1f7e1", "left-facing_fist": "1f91b", "left_right_arrow": "2194",
	"leftwards_arrow_with_hook": "21a9", "lion_face": "1f981", "lock": "1f512", "loud_sound": "1f50a", "lying_face": "1f925", "mag": "1f50d",
	"mag_right": "1f50e", "mailbox_closed": "1f4ea", "man-facepalming": "1f926", "man-shrugging": "1f937", "man_dancing": "1f57a",
	"meat_on_bone": "1f356", "medal": "1f396", "mega": "1f4e3", "metro": "1f687", "money_mouth_face": "1f911", "moneybag": "1f4b0", "mouse": "1f42d",
	"mouse2": "1f401", "musical_note": "1f3b5", "nauseated_face": "1f922", "necktie": "1f454", "negative_squared_cross_mark": "274e",
	"nerd_face": "1f913", "neutral_face": "1f610", "new_moon_with_face": "1f31a", "newspaper": "1f4f0", "no_bell": "1f515", "no_entry_sign": "1f6ab",
	"no_good": "1f645", "notes": "1f3b6", "o": "2b55", "ok": "1f197", "ok_hand": "1f44c", "ok_woman": "1f646", "open_file_folder": "1f4c2",
	"outbox_tray": "1f4e4", "page_facing_up": "1f4c4", "panda_face": "1f43c", "pencil": "1f4dd", "pencil2": "270f", "person_with_pouting_face": "1f64e",
	"pig": "1f437", "pig2": "1f416", "point_up": "261d", "point_up_2": "1f446", "postal_horn": "1f4ef", "poultry_leg": "1f357", "pound": "1f4b7",
	"pushpin": "1f4cc", "rabbit": "1f430", "rabbit2": "1f407", "racehorse": "1f40e", "radioactive_sign": "2622", "raised_back_of_hand": "1f91a",
	"raised_hand_with_fingers_splayed": "1f590", "red_car": "1f697", "right-facing_fist": "1f91c", "robot_face": "1f916", "round_pushpin": "1f4cd",
	"rugby_football": "1f3c9", "satisfied": "1f606", "school_satchel": "1f392", "second_place_medal": "1f948", "simple_smile": "1f642",
	"slightly_frowning_face": "1f641", "slightly_smiling_face": "1f642", "small_red_triangle": "1f53a", "small_red_triangle_down": "1f53b",
	"smiling_face_with_3_hearts": "1f970", "sneezing_face": "1f927", "snowman_without_snow": "26c4", "sound": "1f509", "spock-hand": "1f596",
	"sports_medal": "1f3c5", "star-struck": "1f929", "star2": "1f31f", "stars": "1f320", "steam_locomotive": "1f682", "straight_ruler": "1f4cf",
	"stuck_out_tongue_winking_eye": "1f61c", "sun_with_face": "1f31e", "telephone_receiver": "1f4de", "the_horns": "1f918", "thinking_face": "1f914",
	"third_place_medal": "1f949", "thought_balloon": "1f4ad", "thumbsdown": "1f44e", "thumbsup": "1f44d", "thunder_cloud_and_rain": "26c8",
	"ticket": "1f3ab", "tiger": "1f42f", "tiger2": "1f405", "timer_clock": "23f2", "tired_face": "1f62b", "tophat": "1f3a9", "traffic_light": "1f6a5",
	"train": "1f68b", "train2": "1f686", "triangular_flag_on_post": "1f6a9", "truck": "1f69a", "tumbler_glass": "1f943",
	"twisted_rightwards_arrows": "1f500", "umbrella_with_rain_drops": "2614", "unicorn_face": "1f984", "unlock": "1f513", "up": "1f199",
	"upside_down_face": "1f643", "v": "270c", "vertical_traffic_light": "1f6a6", "waving_black_flag": "1f3f4", "waving_white_flag": "1f3f3", "whale2": "1f40b", "white_check_mark": "2705",
	"white_frowning_face": "2639", "wine_glass": "1f377", "woman-facepalming": "1f926", "woman-shrugging": "1f937", "writing_hand": "270d", "x": "274c",
	"yen": "1f4b4", "zebra_face": "1f993", "zipper_mouth_face": "1f910",
}

// unicodeNames has the names in the Unicode standard that aren't ones here. Slack uses many.
//
//go:embed unicode.txt
var unicodeNames string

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

var standard = func() map[string]string {
	all := map[string]string{}
	for line := range strings.Lines(unicodeNames) {
		name, code, _ := strings.Cut(strings.TrimSpace(line), " ")
		all[name] = code
	}
	return all
}()

// Emoji finds the one that Slack calls name. A skin tone is left out.
func Emoji(name string) (ours, code string, ok bool) {
	name, _, _ = strings.Cut(name, "::")
	if code = codes[name]; code == "" {
		code = standard[name]
	}
	if country, isFlag := strings.CutPrefix(name, "flag-"); isFlag && len(country) == 2 {
		code = flag(country)
	}
	if code == "" {
		code = markup.EmojiCode(name)
	}
	ours = names[code]
	return ours, code, ours != ""
}

// flag is the code of a country's: its two letters, in the letters for that.
func flag(country string) string {
	var parts []string
	for _, r := range country {
		parts = append(parts, strconv.FormatInt(int64(r-'a')+0x1f1e6, 16))
	}
	return strings.Join(parts, "-")
}

// slackNames are what Slack calls an emoji, if that isn't what Zulip does.
var slackNames = func() map[string]string {
	all := map[string]string{}
	for _, name := range slices.Sorted(maps.Keys(codes)) {
		if strings.Contains(name, "man-") || strings.HasPrefix(name, "thumbs") || name == "simple_smile" {
			continue // Slack has a more usual one
		}
		if code := codes[name]; all[code] == "" || len(name) < len(all[code]) {
			all[code] = name
		}
	}
	return all
}()

// EmojiName is what Slack calls one of ours, so that Emoji finds it again.
func EmojiName(ours, code string) string {
	if codes[ours] == code {
		return ours
	}
	if name := slackNames[code]; name != "" {
		return name
	}
	if _, same, _ := Emoji(ours); same == code {
		return ours
	}
	for name, one := range standard {
		if one == code {
			return name
		}
	}
	return ours
}
