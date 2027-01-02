## Purpose
Let people see their health data and manage their own devices and settings in the browser, without Grafana or the command line.

## ADDED Requirements

### Requirement: Sign-in
Every page except the sign-in SHALL need a session. Passwords and sessions SHALL be stored only as hashes, and repeated wrong passwords SHALL be slowed down.

#### Scenario: Not signed in
- **WHEN** somebody opens a page without a valid session
- **THEN** they are sent to the sign-in and see no data

#### Scenario: Guessing
- **WHEN** wrong passwords are entered repeatedly for one name
- **THEN** further attempts for that name are refused for a growing time, whether or not the name exists

#### Scenario: New password
- **WHEN** a password is changed
- **THEN** all other sessions of that person end

### Requirement: Own data only
Pages SHALL read and change data only through the tenant isolation of the database. Administrators SHALL NOT see health data of other people.

#### Scenario: Address of another person's object
- **WHEN** a signed-in person sends the id of another person's device or source
- **THEN** nothing is shown or changed

### Requirement: Today and details
The app SHALL show the latest values with their day, what is unusual, and pages for heart, sleep, activity and body with a selectable period.

#### Scenario: No data yet
- **WHEN** a person has no data
- **THEN** the page says so and leads to connecting a device

#### Scenario: Old value
- **WHEN** the latest value is not from today
- **THEN** its day is shown with it

### Requirement: VO2 max on the heart page
The heart page SHALL show the VO2 max of each sport in a chart of its own. It SHALL say when there is none and what a watch needs to estimate it.

#### Scenario: No value
- **WHEN** Garmin was asked and has never given a VO2 max
- **THEN** the page says so and what it takes, without a chart

#### Scenario: Few values
- **WHEN** there is a value only every few days
- **THEN** the chart shows them without a broken line of averages

#### Scenario: Old value
- **WHEN** the last value is from before the period that is shown
- **THEN** the page names its day

### Requirement: Scores, goals and ranges of the device
The app SHALL show what the device judges itself, and say that it is the opinion of the maker: Body Battery, stress by level, HRV with its range, fitness age, sleep need, and goals. Without data there SHALL be no card for it.

#### Scenario: No data
- **WHEN** a person has none of these values
- **THEN** the pages show no card, goal or range for them

#### Scenario: Goal that moves
- **WHEN** the step goal differs between the days
- **THEN** each day is measured by its own goal, and the chart has no goal line

#### Scenario: Period that is over
- **WHEN** a period in the past is chosen
- **THEN** goals are counted for the days of that period only

### Requirement: Devices
People SHALL be able to pair a phone, revoke a device, connect or disconnect Garmin, and see when each last delivered data.

#### Scenario: Pair a phone
- **WHEN** a person adds a phone and the app is opened over HTTPS
- **THEN** a code, a link and a QR code are shown once

#### Scenario: Garmin key
- **WHEN** a person enters a Garmin key
- **THEN** it is checked, stored encrypted and never shown again

### Requirement: Own names for devices
People SHALL be able to rename each phone, script, watch and app that their data comes from. All pages, dashboards and downloads for a spreadsheet SHALL show the new name. The stored data SHALL NOT change, and new data SHALL still find its source. An empty name for a watch or app SHALL bring the usual one back.

#### Scenario: Watch with a model number
- **WHEN** a person names the source "SM-R930" "My Galaxy Watch"
- **THEN** the pages and Grafana say "My Galaxy Watch", and new data of the watch goes on in the same line

#### Scenario: Name in use
- **WHEN** another source of the person has this name already
- **THEN** nothing changes and the page says so

### Requirement: Size of the data
The devices page SHALL show for each connection, also blocked and disconnected ones, about how much space its data takes with everything made from it, and the total for the person. Estimates SHALL be marked as such and be at most a third off with the usual kinds of data. Beside the total it SHALL show the exact size of the original messages after compression. Opening the page SHALL NOT read the messages or count the readings.

#### Scenario: Several connections
- **WHEN** a person has a phone, a script and Garmin that sent data
- **THEN** each shows its own size, and the total covers all of them

#### Scenario: Not connected any more
- **WHEN** a device was blocked or Garmin was disconnected
- **THEN** the size of its data is still shown and counted in the total

#### Scenario: Two people
- **WHEN** another person has stored data too
- **THEN** it changes no number on the page

#### Scenario: Nothing stored
- **WHEN** nothing has arrived yet
- **THEN** the page says so instead of showing a zero

#### Scenario: Two devices of one kind
- **WHEN** two devices of one kind are connected
- **THEN** they share the space of the values by how many each has sent, or show only the size of their messages if that is not known

#### Scenario: No honest estimate
- **WHEN** the daily summaries behind the estimate are missing for many days or for a metric
- **THEN** only the size of the messages is shown, and the page says that the values need more

#### Scenario: Message that waits
- **WHEN** a message is stored but not read yet, or could not be read
- **THEN** its size is counted

### Requirement: Own settings
People SHALL be able to change their password, source order, insights and retention.

#### Scenario: Turn on deletion
- **WHEN** a person sets a retention period
- **THEN** the app first shows what would be deleted and asks for confirmation

### Requirement: People
Administrators SHALL be able to list people, add them and set a new password. Deleting a person SHALL stay a command on the server.

#### Scenario: Not an administrator
- **WHEN** another person sends such a request
- **THEN** the database refuses it

### Requirement: Self-contained pages
The app SHALL load nothing from other hosts and SHALL refuse requests that change something when they come from another site.

#### Scenario: Form on another site
- **WHEN** a page on another site submits a form to the app
- **THEN** nothing changes

### Requirement: Usable on phones
Pages SHALL work on small screens, with a keyboard, and in light and dark mode. Charts SHALL offer their values as text.

#### Scenario: Small screen
- **WHEN** a page is opened at 360 pixels width
- **THEN** it needs no sideways scrolling

### Requirement: Optional single sign-on in the app
The app SHALL support the same optional identity provider as the dashboards, with groups mapped to people. The provider SHALL NOT make anybody an administrator. Because groups are read at sign-in only, a session that came from the provider SHALL end after one day.

#### Scenario: Unmapped user
- **WHEN** a valid user has no mapped group, or groups of more than one person
- **THEN** sign-in is refused

#### Scenario: Provider offline
- **WHEN** the provider cannot be reached
- **THEN** sign-in with a password still works

#### Scenario: Group changed
- **WHEN** a person loses a group at the provider
- **THEN** an open session ends within a day, and the next sign-in is refused

### Requirement: Any day
The today page SHALL also open for any earlier day, with links to the day before and after. It SHALL compare that day only with what was usual then.

#### Scenario: Look back
- **WHEN** a person opens a day in the past
- **THEN** its values, normal ranges and unusual results of that day are shown, and nothing that came later

#### Scenario: Impossible day
- **WHEN** the day in the address is in the future or not a date
- **THEN** the page for today opens

### Requirement: Any period
The pages for heart, sleep, activity and body, and the comparison of sources, SHALL offer the last 7, 30 and 90 days, the last year, all data and any range between two dates, without needing JavaScript. The period SHALL be part of the address and stay when changing between these pages. Everything that belongs to the period SHALL be calculated for it, and nothing that came later SHALL be used.

#### Scenario: Own dates
- **WHEN** a person enters a first and a last day
- **THEN** charts, averages, normal ranges, training days, workouts and comparisons cover exactly these days, and the heading names them in the date style of the person

#### Scenario: Range in the past
- **WHEN** the range ends before today
- **THEN** its last day counts in full, the average is compared with the same number of days before the range, and sentences and values about the present are not shown

#### Scenario: One step back or on
- **WHEN** a person moves to the period before or after
- **THEN** the range moves by its own length, and never past today

#### Scenario: Long range
- **WHEN** a range is longer than a quarter
- **THEN** one mark in the charts stands for a week, or for a month from two years on, and the page says so

#### Scenario: Another page
- **WHEN** a person changes to another chart page or to another value on the comparison
- **THEN** the period stays the same

#### Scenario: Dates that make no sense
- **WHEN** a date in the address does not exist, lies in the future, comes after the last day, or the range is longer than the limit
- **THEN** the page corrects the period and says how in one sentence

#### Scenario: Range without data
- **WHEN** nothing was measured in the range
- **THEN** the page says so, and when its data begins if that was later

### Requirement: Step of the charts
Each person SHALL be able to choose whether one mark in the charts stands for a day, a week or a month, or leave it to the app. The choice SHALL be part of the address, stay when the period or the page changes and work without JavaScript. Only steps that give a readable chart for the period SHALL be offered.

#### Scenario: Days of a year
- **WHEN** a person looks at the last year and chooses days
- **THEN** the charts have one mark for each day of that year

#### Scenario: Step that does not fit
- **WHEN** days are chosen and the person changes to a period of many years
- **THEN** the app chooses the step, and days count again when the person goes back to a shorter period

### Requirement: Pulse of another device
A workout whose source sent no pulse curve SHALL show the pulse that another source of the person measured at the same time, if it covers at least half of the workout, and name that source. The order of sources that the person chose for the pulse SHALL decide between several. A curve of the workout itself SHALL always win, and nothing that a source sent SHALL be changed.

#### Scenario: Walking pad and watch
- **WHEN** a walking pad recorded a walk and a watch measured the pulse during it
- **THEN** the walk shows the curve, the average and the highest pulse, and says which watch measured them

#### Scenario: Watch was not worn
- **WHEN** the other device measured for less than half of the workout
- **THEN** no pulse is shown, and the page says why

#### Scenario: Watch sends later
- **WHEN** the readings of the watch arrive after the workout
- **THEN** the workout gets its pulse by itself

### Requirement: Workouts of one sport
The activity page SHALL let a person list only the workouts of one sport, with their number and total time. The choice SHALL be part of the address, stay when the period changes and work without JavaScript.

#### Scenario: Choose a sport
- **WHEN** a person did several sports in the period and chooses one
- **THEN** the list has only this sport, and the page says how many workouts there were and how long they took in all

#### Scenario: Not in this period
- **WHEN** the chosen sport does not occur in the period
- **THEN** the page says so, and all sports of the period can still be chosen

### Requirement: The week at a glance
The today page SHALL compare the last 7 days with the 7 days before for sleep, steps and workout time, and say how many days had data.

#### Scenario: Too few days
- **WHEN** one of the two weeks has fewer than 4 days with data
- **THEN** no comparison is made for that value

### Requirement: Values that move together
The app SHALL show the stored links between metrics with the number of days behind them, and say that a link is not a cause.

#### Scenario: No links
- **WHEN** no link passed the test
- **THEN** the page says so and invents none

### Requirement: On the home screen
Phones and computers SHALL be able to install the app on the home screen. Where the browser allows it, a button SHALL do so, and otherwise the app SHALL show the steps. The app SHALL NOT keep health data on the phone for use without a connection.

#### Scenario: Browser can install
- **WHEN** the browser offers to install the app and a person chooses the button
- **THEN** the browser asks for confirmation and installs it

#### Scenario: iPhone
- **WHEN** a person opens the settings on an iPhone
- **THEN** they see the steps for the home screen, and that messages need it

#### Scenario: Without HTTPS
- **WHEN** the page was opened without HTTPS from another machine
- **THEN** it says that installing needs the https address

#### Scenario: Installed already
- **WHEN** the installed app is open
- **THEN** it does not offer to install itself

#### Scenario: Server away
- **WHEN** the app is opened from the home screen and the server cannot be reached
- **THEN** no earlier health data is shown

### Requirement: Steps for every client
The app SHALL offer each supported way to connect, chosen by what the person owns and the system it runs on, with complete steps for that combination. It SHALL say what does not work, and SHALL NOT offer a combination that is not supported as if it were.

#### Scenario: Phone or watch
- **WHEN** a person chooses their phone or watch
- **THEN** they see which app reads it, how to install it, which permissions it needs, how to pair it and how to check that data arrives

#### Scenario: Android app from two places
- **WHEN** a person connects an Android phone
- **THEN** they can choose between the official app, with a link to it, and a build of their own, and see what each choice means

#### Scenario: Computer
- **WHEN** a person chooses a script on Linux, macOS or Windows
- **THEN** they get commands for that system to pair, to send a first value and to send regularly, with the address of this server filled in

#### Scenario: Home Assistant
- **WHEN** a person chooses Home Assistant
- **THEN** they see how to install the integration, where to enter the address and the code, how to choose what is sent and how to send older data

#### Scenario: First data
- **WHEN** a device was paired
- **THEN** the page shows whether it has sent something yet, and what to check if it has not

#### Scenario: Way is turned off
- **WHEN** the server has not enabled a way to connect
- **THEN** the page says so and names what the person who runs the server must change

### Requirement: Region and format
Each person SHALL be able to choose, for themselves only, how dates and times are written, on which day a week starts and whether weights, distances and temperatures are shown in metric or US units. Every page of the app SHALL follow the choice. Stored values SHALL stay metric.

#### Scenario: Nothing chosen
- **WHEN** a person has never changed these settings
- **THEN** dates look like 28 Dec 2026, times use 24 hours, weeks start on Monday and values are metric

#### Scenario: Two people
- **WHEN** one person changes the date style, the clock, the week start or the units
- **THEN** all pages of that person change, and nothing changes for anybody else

#### Scenario: A difference in temperature
- **WHEN** a change or difference of a temperature is shown in Fahrenheit
- **THEN** only its size is converted, without the 32 degrees between the two scales

### Requirement: Light or dark
Each person SHALL be able to choose light pages, dark pages or the setting of their device, from every page. The choice SHALL count for that person on every device on which they sign in.

#### Scenario: Nothing chosen
- **WHEN** a person has never chosen
- **THEN** the pages follow the device

#### Scenario: Dark chosen on a light device
- **WHEN** a person chooses dark
- **THEN** they stay on the page they were on, and all their pages are dark until they choose something else

### Requirement: Pages in the bar
Each person SHALL be able to choose which one to five pages are in the bar and in which order. All other pages SHALL stay in the menu. Without a choice, the bar SHALL have Today, Heart, Sleep, Activity and Body.

#### Scenario: Goals in the bar
- **WHEN** a person puts Goals in the bar in place of Body
- **THEN** Goals is in the bar and Body in the menu, on every device on which they sign in

#### Scenario: Page that they may not open
- **WHEN** an administrator has People in the bar and stops being one
- **THEN** the page is neither in the bar nor in the menu

### Requirement: About page
The menu SHALL have a page that says what vitalsink is, how it treats data, which version runs, and where its source code, documentation and place for reports are. Opening the page SHALL NOT contact another host, and its links SHALL NOT tell other sites the address of the server.

#### Scenario: Find the source code
- **WHEN** a person opens About in the menu
- **THEN** they see the version that runs and a link to the source code on GitHub

#### Scenario: Follow a link
- **WHEN** a person follows a link to another site
- **THEN** it opens in a tab of its own, and that site does not learn where the person came from

### Requirement: Which source to show
Each person SHALL be able to choose, for every metric that more than one of their sources measured, which source the pages, insights and dashboards show, in one step from the settings and from the comparison. On a day without data of the chosen source, the next one in the order SHALL be shown.

#### Scenario: One device per metric
- **WHEN** a person chooses one watch for steps and another one for sleep
- **THEN** each metric shows its own watch, and other metrics do not change

#### Scenario: The chosen one has a gap
- **WHEN** the chosen source has no data for a day and another one has
- **THEN** the value of the other one is shown for that day

#### Scenario: Back to automatic
- **WHEN** a person chooses Automatic
- **THEN** the normal order counts again, also for sources that come later

### Requirement: Change the time zone
Each person SHALL be able to change their own time zone. The page SHALL say before saving what happens to past days. Days, figures and insights SHALL then be calculated again for the new zone. Readings that brought their own local time SHALL keep their day.

#### Scenario: Around midnight
- **WHEN** the zone changes and a reading without a local time falls on another day there
- **THEN** both days are calculated again and the reading counts once, on its new day

#### Scenario: Readings were deleted
- **WHEN** a day in the new zone would lack readings that retention has deleted
- **THEN** this day keeps the figures it had, and no figure of a deleted day is lost or changed

#### Scenario: Unknown zone
- **WHEN** the zone is not one that the database knows
- **THEN** nothing is changed and the page says so

#### Scenario: New person
- **WHEN** an administrator opens the form to add a person
- **THEN** the zone of the browser is suggested, or the zone of the administrator without JavaScript

### Requirement: Download your data
Each person SHALL be able to download all their health data as one ZIP file from the settings. It SHALL contain spreadsheets of daily figures, readings, sleep and workouts, the complete export, all original messages as they arrived, and a text that explains the files, kinds, times and units. The page SHALL say that the file is not encrypted.

#### Scenario: Every source
- **WHEN** a person has originals from every adapter and of every kind, read or not
- **THEN** each one is in the file, unchanged, in a folder per source and kind, and the text says what each folder holds

#### Scenario: Something was deleted before
- **WHEN** the person let vitalsink delete old originals or readings
- **THEN** the text says which period is missing, and the complete export lists each day whose readings were deleted

#### Scenario: Many gigabytes
- **WHEN** the originals are larger than the memory of the server
- **THEN** the download is written while it is read, and memory use does not grow with its size

#### Scenario: Two people
- **WHEN** a person downloads their data
- **THEN** the file holds everything of theirs from one moment, and nothing of anybody else

#### Scenario: Access data
- **WHEN** the file is searched for tokens, password hashes, sessions and Garmin keys
- **THEN** none are found

#### Scenario: Interrupted
- **WHEN** the download fails or the server stops halfway
- **THEN** the connection is broken off, and the partial file cannot be opened as a complete one

#### Scenario: Browser goes away
- **WHEN** the person cancels the download
- **THEN** the queries for it end

#### Scenario: Long download
- **WHEN** the download takes longer than the server allows for other pages, and data still flows
- **THEN** it continues to the end

#### Scenario: Second download
- **WHEN** a person starts a download while one of theirs is running
- **THEN** the second is refused with an explanation

#### Scenario: Text of a device
- **WHEN** a device sent a name that a spreadsheet would run as a formula
- **THEN** the spreadsheet shows it as text, and no file name in the ZIP contains it

### Requirement: Compare sources
Each person SHALL see, for every metric that more than one of their sources measured, the values of all these sources side by side and how far they are apart. Averages and differences SHALL only use days on which both sources have data. The page SHALL NOT say which source is right.

#### Scenario: Two watches
- **WHEN** two watches counted steps in the period
- **THEN** the page shows a line for each, the average difference and the day with the largest one

#### Scenario: Only one was worn
- **WHEN** only one of the two has data for a day
- **THEN** that day is not part of the average or the difference

#### Scenario: Same measurement twice
- **WHEN** two sources have exactly the same totals on almost every day
- **THEN** the page says that one is probably a copy of the other

#### Scenario: Nothing in common
- **WHEN** no metric comes from more than one source
- **THEN** the page says so and how to connect another device

#### Scenario: Names that people know
- **WHEN** a phone that a person gave a name when pairing sent data
- **THEN** its sources carry this name, together with the name of the app that measured, and no internal name

### Requirement: Sync history
Each person SHALL see what arrived from each of their sources, when, and whether it could be read, newest first and for each day. Failures SHALL be explained in plain words, with what to do. Messages of one source and day that ended the same way SHALL be shown together.

#### Scenario: Two people
- **WHEN** a person opens the history
- **THEN** it shows only their own messages and fetches

#### Scenario: Many small messages
- **WHEN** a phone sent hundreds of messages on one day
- **THEN** they are one entry with their total, and each hour can be opened

#### Scenario: Only problems
- **WHEN** a person chooses to see only problems
- **THEN** entries that failed or were read in part stay, also those of days long ago

#### Scenario: Nothing new
- **WHEN** Garmin was asked and had nothing new, or did not answer
- **THEN** the history shows that too

#### Scenario: Kept but not shown
- **WHEN** a message holds only items of kinds that have no metric
- **THEN** its entry says that they are kept and not shown, and it does not count as a problem

### Requirement: Try again
The app SHALL let each person fetch from Garmin at once and read their failed messages again. This SHALL NOT store a value twice, and SHALL NOT ask Garmin earlier than Garmin allowed.

#### Scenario: Fetch twice
- **WHEN** a person asks for a fetch while one waits or runs
- **THEN** no second one is added and the page says so

#### Scenario: Garmin asked to wait
- **WHEN** a person asks for a fetch before that time
- **THEN** nothing is sent to Garmin and the page says when it is possible

#### Scenario: Still not readable
- **WHEN** a message is read again and fails again
- **THEN** it stays stored and in the history as failed

#### Scenario: Message of somebody else
- **WHEN** a person sends the id of a message that is not theirs
- **THEN** nothing happens, and the answer is the same as for an id that does not exist

### Requirement: Start background work
Administrators SHALL be able to start background jobs early, with either job engine. Jobs that delete data SHALL keep to their own time.

#### Scenario: Not an administrator
- **WHEN** another person sends such a request
- **THEN** it is refused

#### Scenario: Job that deletes
- **WHEN** an administrator asks for the job that deletes old data
- **THEN** it is refused

### Requirement: Nickname
Each person SHALL be able to choose a nickname in any language. Their own pages SHALL show it instead of the user name. Sign-in, single sign-on, operator commands and the list of people for administrators SHALL keep the user name.

#### Scenario: Nickname chosen
- **WHEN** a person saves a nickname
- **THEN** the header, the menu and the letter beside it show the nickname, and the person still signs in with the user name

#### Scenario: Nickname removed
- **WHEN** a person saves an empty nickname
- **THEN** their pages show the user name again

#### Scenario: Characters that deceive
- **WHEN** a nickname has control characters, characters that change the direction of text, nothing visible, or more than 40 characters
- **THEN** it is refused with the reason, and the old one stays

#### Scenario: Name of somebody else
- **WHEN** a person takes the user name of another person as nickname
- **THEN** administrators still see both people under their user names

### Requirement: Share a picture
The app SHALL make a picture of a card, a chart, a workout or a summary for the signed-in person, who can download it without JavaScript or hand it to another app where the browser can do that. The person SHALL see the picture before. The server SHALL NOT publish anything, and SHALL NOT offer addresses that work without the session.

#### Scenario: Preview
- **WHEN** a person chooses to share something
- **THEN** the page shows the picture with the chosen look, shape and details, and the download is the same picture

#### Scenario: Somebody else's data
- **WHEN** a person opens the address of a picture of another person's workout, or without a session
- **THEN** they get no picture of it, and the answer is the same as for a workout that does not exist

#### Scenario: True summaries
- **WHEN** the app offers a summary, such as the best day of the week, a row of nights or the most steps in a day
- **THEN** it is calculated from the person's own data, names its basis, and is left out with too little data

#### Scenario: Many requests
- **WHEN** a person asks for many pictures at once
- **THEN** only a few are made at the same time, and the others wait or are refused

### Requirement: Private pictures
A picture SHALL hold nothing about the person or the server that its preview does not show. The user name, the names of devices and the address of the server SHALL never be in it. The nickname, the date and time of what it shows, and the shape of a route SHALL only be in it when the person ticks them, and nothing is ticked at first. Usual times are not such a time, for example when somebody shares their usual bed times.

#### Scenario: Nickname ticked
- **WHEN** a person ticks the nickname
- **THEN** the picture shows it, and without the tick the same picture has no name

#### Scenario: No nickname
- **WHEN** a person has no nickname
- **THEN** the tick cannot be used, and the page leads to the settings and never offers the user name

#### Scenario: Route of a workout
- **WHEN** a person ticks the route
- **THEN** the picture shows its shape without map, place or scale, and without the parts near the start and the end

#### Scenario: Hidden information
- **WHEN** somebody examines the file
- **THEN** it has no text, time or program name in its metadata, and its file name says nothing about the person

### Requirement: Route of a workout
The page of a workout with a route SHALL draw it as a line with its start, its finish and a scale, coloured by speed or by pulse if these are known. Nothing about the route SHALL be sent to another server.

#### Scenario: Choice of the colour
- **WHEN** a workout has a route, speed and pulse
- **THEN** the person can switch between both, and the legend names the lowest and highest value

#### Scenario: No route
- **WHEN** a workout has no route
- **THEN** its page says nothing about one

### Requirement: Map of all routes
The system SHALL show the routes of all workouts on one map, grouped by area and limited to a year if chosen, each linked to its workout. A timeline SHALL show how they were added over time. The names of cities SHALL come from a list in the program, so that no other server learns where a person was.

#### Scenario: Several cities
- **WHEN** routes lie in two cities far apart
- **THEN** the person can switch between the two, named after the nearest city

#### Scenario: Two devices
- **WHEN** two devices recorded the same walk
- **THEN** it is on the map once

#### Scenario: No script
- **WHEN** the browser runs no scripts
- **THEN** all routes of the choice are visible, and only the timeline control and the zoom are missing

### Requirement: Summary of a week
The system SHALL show a full week, Monday to Sunday in the time zone of the person: sleep, steps, distance on foot, active minutes, resting pulse and workouts, each beside what is usual in the weeks before. Without a date it SHALL show the last full week. Every day and workout SHALL count once, also with several devices. The page SHALL state facts only, without advice or judgement.

#### Scenario: Usual week
- **WHEN** a week and at least 3 of the 8 weeks before it have 4 days with data
- **THEN** each figure is compared with the middle one of these weeks

#### Scenario: Too little data
- **WHEN** there are fewer days or weeks
- **THEN** the figure is shown, the page says that it was not compared, and how much data that needs

#### Scenario: Week that is not over
- **WHEN** the address names the present week, a later one or no real date
- **THEN** the last full week is shown

#### Scenario: Record
- **WHEN** a day of the week still holds an all-time record
- **THEN** the page names it

#### Scenario: A week has just ended
- **WHEN** a person opens Today from Monday to Wednesday, and the last week can be compared
- **THEN** one sentence about the last week leads to its page

### Requirement: Streets from the own server
If the operator provides a map file, the system SHALL show streets under the routes of the map and of a workout. Everything needed for this SHALL come from the own server, only for signed-in people, and no address SHALL say which place somebody looks at. The routes, the choices and the timeline SHALL work as without streets, and the origin of the map data SHALL be named on the map.

#### Scenario: Map file
- **WHEN** the file covers the area of the routes
- **THEN** the routes lie on streets, and a click on one opens its workout

#### Scenario: No map file
- **WHEN** there is no file, it cannot be used, or it does not cover the area
- **THEN** the page shows the drawing without streets and loads nothing for them

#### Scenario: Browser without graphics
- **WHEN** the browser runs no scripts or cannot draw the map
- **THEN** the drawing without streets stays

#### Scenario: Not signed in
- **WHEN** somebody without a session asks for the map file
- **THEN** they get nothing of it

### Requirement: All-time figures
The system SHALL show what a person has done since their first data: sums, records with their day, milestones, each sport and each year. Every day and workout SHALL count once, also with several devices. An estimate SHALL be marked as one.

#### Scenario: Record
- **WHEN** a day has the most steps of all days
- **THEN** the page names the number and the day, with a link to it

#### Scenario: Bike ride in the distance of a day
- **WHEN** a device counts a ride as distance of the day, far more than the steps can cover
- **THEN** this day is left out of the distance on foot

#### Scenario: Little data
- **WHEN** a figure was never measured
- **THEN** it is left out, not shown as zero

### Requirement: Notes on days
A person SHALL be able to write a note of up to 80 characters about one day or several, change it and remove it. Charts by day SHALL mark these days, with the text beside the values and in the table. A note SHALL be part of the download of all data. It SHALL NOT be on shared pictures, in logs or visible to other people.

#### Scenario: Several days
- **WHEN** a person writes "sick" about three days
- **THEN** each of these days shows it, and the charts of all pages and of the comparison mark them

#### Scenario: Shared chart
- **WHEN** a chart with a marked day is shared as a picture
- **THEN** the picture shows neither the mark nor the text

#### Scenario: Hidden characters
- **WHEN** a note has line breaks, characters that change the direction of text, nothing visible or more than 80 characters
- **THEN** it is refused with the reason, and what was typed stays in the form
