package samsung

// activities are the exercise types of the SDK, by the names that Health Connect uses
// where it has one:
// https://developer.samsung.com/health/android/data/api-reference/EXERCISE_TYPE.html
var activities = map[string]string{
	"0": "other", "1001": "walking", "1002": "running",
	"2001": "baseball", "2002": "softball", "2003": "cricket",
	"3001": "golf", "3002": "billiards", "3003": "bowling",
	"4001": "hockey", "4002": "rugby", "4003": "basketball", "4004": "soccer", "4005": "handball", "4006": "football_american",
	"5001": "volleyball", "5002": "beach_volleyball",
	"6001": "squash", "6002": "tennis", "6003": "badminton", "6004": "table_tennis", "6005": "racquetball",
	"7001": "tai_chi", "7002": "boxing", "7003": "martial_arts",
	"8001": "ballet", "8002": "dancing", "8003": "ballroom_dancing",
	"9001": "pilates", "9002": "yoga",
	"10001": "stretching", "10002": "jump_rope", "10003": "hula_hoop",
	"10004": "strength_training", "10005": "strength_training", "10006": "strength_training", "10007": "circuit_training",
	"10008": "strength_training", "10009": "jumping_jacks", "10010": "strength_training", "10011": "strength_training",
	"10012": "strength_training", "10013": "strength_training", "10014": "strength_training", "10015": "strength_training",
	"10016": "strength_training", "10017": "strength_training", "10018": "strength_training", "10019": "strength_training",
	"10020": "strength_training", "10021": "strength_training", "10022": "strength_training", "10023": "strength_training",
	"10024": "strength_training", "10025": "strength_training", "10026": "strength_training", "10027": "strength_training",
	"11001": "skating", "11002": "hang_gliding", "11003": "pistol_shooting", "11004": "archery", "11005": "horseback_riding",
	"11007": "biking", "11008": "frisbee_disc", "11009": "skating",
	"12001": "aerobics",
	"13001": "hiking", "13002": "rock_climbing", "13003": "backpacking", "13004": "mountain_biking", "13005": "orienteering",
	"14001": "swimming", "14002": "aquarobics", "14003": "canoeing", "14004": "sailing", "14005": "scuba_diving",
	"14006": "snorkeling", "14007": "kayaking", "14008": "kitesurfing", "14009": "rafting", "14010": "rowing",
	"14011": "windsurfing", "14012": "yachting", "14013": "water_skiing",
	"15001": "stair_climbing_machine", "15002": "strength_training", "15003": "biking_stationary", "15004": "rowing_machine",
	"15005": "running_treadmill", "15006": "elliptical",
	"16001": "cross_country_skiing", "16002": "skiing", "16003": "ice_dancing", "16004": "ice_skating", "16006": "ice_hockey",
	"16007": "snowboarding", "16008": "alpine_skiing", "16009": "snowshoeing",
}
