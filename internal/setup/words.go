package setup

// words are short, common, easy to type on a phone, and distinct from each
// other. 256 words: 4 of them give 32 bits, enough for a key that lives 24
// hours behind a rate limit and burns after 20 wrong tries (D1, D2).
var words = [256]string{
	"acid", "acorn", "actor", "adult", "agent", "alarm", "album", "alley",
	"amber", "angle", "ankle", "apple", "apron", "arena", "arrow", "atlas",
	"attic", "audio", "avocado", "award", "bacon", "badge", "bagel", "baker",
	"bamboo", "banana", "banjo", "barn", "basil", "beach", "beard", "beetle",
	"bell", "bench", "berry", "bike", "bingo", "birch", "bison", "blade",
	"blanket", "bloom", "board", "boat", "bonus", "boot", "bottle", "brain",
	"brick", "bridge", "brook", "brush", "bucket", "buffalo", "bundle", "burger",
	"butter", "button", "cabin", "cable", "cactus", "camel", "camera", "candle",
	"canoe", "canyon", "carpet", "carrot", "castle", "cattle", "cedar", "cello",
	"chair", "chalk", "cherry", "chess", "chili", "cider", "cinema", "circus",
	"citrus", "clay", "cliff", "clock", "cloud", "clover", "coach", "cobra",
	"cocoa", "coffee", "comet", "copper", "coral", "cotton", "cougar", "crab",
	"crane", "crater", "crayon", "cricket", "crown", "cup", "curtain", "daisy",
	"desert", "diamond", "dinner", "dolphin", "donkey", "dragon", "drum", "duck",
	"eagle", "earth", "easel", "echo", "elbow", "elephant", "elm", "engine",
	"falcon", "feather", "fence", "fern", "ferry", "fiddle", "field", "fig",
	"flag", "flame", "flute", "forest", "fossil", "fox", "frog", "garden",
	"garlic", "gecko", "ginger", "giraffe", "glacier", "glove", "goat", "gold",
	"grape", "guitar", "hammer", "harbor", "harp", "hazel", "helmet", "heron",
	"hill", "honey", "horse", "igloo", "island", "ivory", "jacket", "jaguar",
	"jelly", "jungle", "kayak", "kettle", "kitten", "kiwi", "koala", "ladder",
	"lagoon", "lamp", "lantern", "laptop", "lemon", "lily", "lion", "lizard",
	"lobster", "lotus", "magnet", "mango", "maple", "marble", "meadow", "melon",
	"mirror", "monkey", "moon", "moose", "mountain", "muffin", "noodle", "oak",
	"ocean", "olive", "onion", "orange", "orbit", "otter", "owl", "oyster",
	"paddle", "panda", "paper", "parrot", "peach", "peanut", "pearl", "pebble",
	"pepper", "piano", "pigeon", "pillow", "pine", "pirate", "planet", "plum",
	"pocket", "pony", "potato", "puzzle", "quilt", "rabbit", "radio", "raven",
	"river", "robot", "rocket", "saddle", "salmon", "sandal", "seal", "shark",
	"silver", "snail", "spider", "spoon", "squid", "star", "storm", "sugar",
	"tiger", "tomato", "tulip", "turtle", "violin", "walnut", "whale", "zebra",
	"anchor", "basket", "candy", "dingo", "ember", "flint", "grove", "hippo",
}
