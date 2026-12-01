CREATE TABLE design_editor_settings (
 id INT PRIMARY KEY,
 version BIGINT NOT NULL,
 settings JSON NOT NULL
) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4;
INSERT INTO design_editor_settings(id,version,settings) VALUES(1,1,'{"disabledFilters":[],"disabledLayouts":[],"suggestions":[{"title":"做一张宣传海报","prompt":"设计一张蓝色宣传海报，标题“让创意发生”，简洁留白，突出上传的图片。","layout":"poster"},{"title":"生成产品展示卡片","prompt":"设计一张暖色产品卡片，标题“发现生活之美”，左侧文字右侧产品图片。","layout":"card"},{"title":"制作介绍长图","prompt":"制作一张产品介绍长图，标题“每个细节都值得看见”，保留图片展示区和文字说明。","layout":"detail"}]}');
