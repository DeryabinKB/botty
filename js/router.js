'use strict';
// Never add a grant. Narrow the advertised catalog only for recognized intents.
// Mode, provider allow-list and per-tool permissions still apply at execution.
const toolGroups=[
 [/вычисл|посчита|расч[её]т|сумм|сколько|процент|калькулят|[0-9]\s*[-+*/×^]\s*[0-9]|calculat/i,'calculator'],
 [/файл|папк|документ|сортир|сохрани|запиши|загрузк|рабоч(ий|ем) стол|переимен|каталог|прочита|отч[её]т|таблиц|[.](txt|js|py|json|pdf|docx?|xlsx?|html?|md)\b|\b(file|folder|document)\b/i,'list_files find_files search_documents read_file write_file move_file delete_file create_document sort_files test_html calculator'],
 [/браузер|сайт|страниц|ссылк|поиск|интернет|найди|новост|цен[уыа]|https?:|\bweb\b/i,'web_search browser find_files search_documents'],
 [/погод|температур|прогноз/i,'weather'],
 [/пк(?![а-я])|компьютер|нагруз|грузит|процесс|озу|памят|диск|процессор|видеокарт|\b(cpu|ram|gpu|pc)\b/iu,'pc_status win_load'],
 [/громк|звук|микрофон|наушник|динамик|аудио|тише|громче/i,'win_audio_set win_audio_list'],
 [/запуст|откро|закро|приложен|программ|окон|окн|окош|кнопк|нажм|введи|клик|экран/i,'list_windows manage_window open_app win_apps win_ui_list win_ui_act screenshot browser'],
 [/скрин|изображ|скриншот|снимок/i,'screenshot'],
 [/план|этап|шагам/i,'task_plan'],
 [/запомни|заметк/i,'remember'],
 [/напом|будильник/i,'list_reminders set_reminder'],
 [/буфер/i,'read_clipboard'],
 [/дома|домой|ноут|принтер|выключи|включи|перезагрузи/i,'home_status home_command'],
 [/ремонт|почин|журнал/i,'repair_log']
];
function toolsFor(question='',requested=''){
 const catalog=activeTools();
 if(!state?.prefs?.focusTools||!question)return catalog;
 // Do not infer the user's intention from attached file contents.
 const text=question.split('\n\nЗапрос пользователя: ').at(-1).toLowerCase();
 const names=new Set([requested]);
 for(const [re,group] of toolGroups)if(re.test(text))for(const name of group.split(' '))names.add(name);
 for(const t of catalog)if(text.includes(t.name)||text.includes(t.title.toLowerCase()))names.add(t.name);
 const found=catalog.filter(t=>names.has(t.name));
 if(!found.length || /все инструменты|весь набор|all tools/.test(text))return catalog;
 return catalog.filter(t=>names.has(t.name)||t.external);
}
$('focusTools').onchange=async()=>{
 const old=!!state?.prefs?.focusTools;
 if(!state||busy||saving){$('focusTools').checked=old;return}
 state.prefs.focusTools=$('focusTools').checked;
 if(!await save())state.prefs.focusTools=$('focusTools').checked=old;
};
